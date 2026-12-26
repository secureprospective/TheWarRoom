package serverhttp

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/accounts"
	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/flight"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
)

const InvalidationPath = "/v1/native/invalidations"

// Stream budget: each league holds at most streamsPerSeat per seated franchise plus streamHeadroom (the
// commissioner's and an unseated league's devices), and one device holds at most streamsPerDevice.
const (
	streamsPerSeat   = 3
	streamHeadroom   = 8
	streamsPerDevice = 2
)

// leagueStreamBudget scales with the league so every seated owner's phone, desktop and tablet fit.
func leagueStreamBudget(seated int) int { return streamsPerSeat*max(seated, 0) + streamHeadroom }

// streamBudget counts open streams per league and per device.
type streamBudget struct {
	mu      sync.Mutex
	devices map[string]int
	active  map[string]int
}

// acquire takes one stream slot for league and device; release must follow a true result.
func (b *streamBudget) acquire(league, device string, seated int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.active[league] >= leagueStreamBudget(seated) || b.devices[device] >= streamsPerDevice {
		return false
	}
	b.active[league]++
	b.devices[device]++
	return true
}

// release frees one stream slot for league and device, reporting whether league now has zero streams.
func (b *streamBudget) release(league, device string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	lastForLeague := false
	if b.active[league]--; b.active[league] == 0 {
		delete(b.active, league)
		lastForLeague = true
	}
	if b.devices[device]--; b.devices[device] == 0 {
		delete(b.devices, device)
	}
	return lastForLeague
}

// hasActive reports whether league currently has at least one open stream.
func (b *streamBudget) hasActive(league string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active[league] > 0
}

func releaseInvalidationSlot(budget *streamBudget, cache *invalidationCache, league, device string, acquired bool) {
	if acquired {
		if budget.release(league, device) {
			cache.drop(league)
		}
		return
	}
	if !budget.hasActive(league) {
		cache.drop(league)
	}
}

// invalidationCache shares one RevisionSnapshot per (league, head, epoch) across all open SSE
// streams and memoizes RevisionSnapshot.For per owner.
type invalidationCache struct {
	mu            sync.Mutex
	leagues       map[string]*leagueHeadEntry
	flights       flight.Group[string, invalidationResult]
	buildSnapshot func([]commissioner.Record, time.Time) *commissioner.RevisionSnapshot
}

type leagueHeadEntry struct {
	snap *leagueHeadSnap
}

type invalidationResult struct {
	snap *leagueHeadSnap
	next time.Time
	ok   bool
}

type leagueHeadSnap struct {
	head     int64
	epoch    int
	records  []commissioner.Record
	revSnap  *commissioner.RevisionSnapshot
	ownerMu  sync.Mutex
	ownerRev map[string]int64
}

func newInvalidationCache() *invalidationCache {
	return &invalidationCache{
		leagues:       make(map[string]*leagueHeadEntry),
		buildSnapshot: commissioner.NewRevisionSnapshot,
	}
}

func (c *invalidationCache) drop(league string) {
	c.mu.Lock()
	delete(c.leagues, league)
	c.mu.Unlock()
}

func (s *leagueHeadSnap) revisionFor(principal string) int64 {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if rev, ok := s.ownerRev[principal]; ok {
		return rev
	}
	rev := s.revSnap.For(principal)
	s.ownerRev[principal] = rev
	return rev
}

func matchInvalidationSnap(snap *leagueHeadSnap, head int64, now time.Time, kickoffs []time.Time) (*leagueHeadSnap, time.Time, bool) {
	if snap == nil || snap.head < head {
		return nil, time.Time{}, false
	}
	epoch, next, ok := commissioner.ReadingEpoch(snap.records, now, kickoffs)
	if !ok || epoch != snap.epoch {
		return nil, time.Time{}, false
	}
	return snap, next, true
}

func (c *invalidationCache) buildSnap(ctx context.Context, league string, entry *leagueHeadEntry, head int64, now time.Time, kickoffs []time.Time, build func([]commissioner.Record, time.Time) *commissioner.RevisionSnapshot, load func(context.Context) ([]commissioner.Record, error)) (invalidationResult, error) {
	loadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	records, loadErr := load(loadCtx)
	if loadErr != nil {
		return invalidationResult{}, fmt.Errorf("load invalidation records: %w", loadErr)
	}
	epoch, next, ok := commissioner.ReadingEpoch(records, now, kickoffs)
	snap := &leagueHeadSnap{
		head:     head,
		epoch:    epoch,
		records:  records,
		revSnap:  build(records, now),
		ownerRev: make(map[string]int64),
	}
	if ok {
		c.mu.Lock()
		if c.leagues[league] == entry && (entry.snap == nil || head >= entry.snap.head) {
			entry.snap = snap
		}
		c.mu.Unlock()
	}
	return invalidationResult{snap: snap, next: next, ok: ok}, nil
}

func (c *invalidationCache) get(ctx context.Context, league string, head int64, now time.Time, kickoffs []time.Time, load func(context.Context) ([]commissioner.Record, error)) (*leagueHeadSnap, time.Time, bool, error) {
	for {
		c.mu.Lock()
		entry := c.leagues[league]
		if entry != nil {
			if snap, next, ok := matchInvalidationSnap(entry.snap, head, now, kickoffs); ok {
				c.mu.Unlock()
				return snap, next, true, nil
			}
		} else {
			entry = &leagueHeadEntry{}
			c.leagues[league] = entry
		}
		build := c.buildSnapshot
		c.mu.Unlock()
		res, joined, err := c.flights.Do(ctx, league, nil, func(fctx context.Context) (invalidationResult, error) {
			return c.buildSnap(fctx, league, entry, head, now, kickoffs, build, load)
		})
		if err != nil {
			return nil, time.Time{}, false, fmt.Errorf("wait for invalidation snapshot: %w", err)
		}
		if !joined {
			return res.snap, res.next, res.ok, nil
		}
		if !res.ok {
			if res.snap != nil && res.snap.head >= head {
				return res.snap, res.next, false, nil
			}
			continue
		}
		if snap, next, ok := matchInvalidationSnap(res.snap, head, now, kickoffs); ok {
			return snap, next, true, nil
		}
	}
}

func (h Hosted) loadInvalidationSnap(ctx context.Context, cache *invalidationCache, league string, head int64) (*leagueHeadSnap, time.Time, bool, error) {
	pin := h.pin(ctx, league)
	if pin.Err != nil {
		return nil, time.Time{}, false, fmt.Errorf("invalidation pin: %w", pin.Err)
	}
	return cache.get(ctx, league, head, h.Store.Now(), pin.Football.Kickoffs(), func(ctx context.Context) ([]commissioner.Record, error) {
		return pin.Store.SharedCommissionerRecords(ctx, league)
	})
}

func admitInvalidationRead(ctx context.Context, gate accountAdmission, league, account string, records []commissioner.Record) error {
	if err := gate.Admit(ctx, commissioner.Access{
		League:    league,
		Operation: "commish.ledger.read",
		Mode:      "read",
		Principal: account,
		Records:   records,
	}); err != nil {
		return fmt.Errorf("invalidation read refused: %w", err)
	}
	return nil
}

func (h Hosted) openInvalidationStream(w http.ResponseWriter, r *http.Request, cache *invalidationCache, league string) (accountAdmission, string, int64, *leagueHeadSnap, int, bool) {
	gate, device := h.invalidationGate(w, r, league)
	if device == "" {
		return accountAdmission{}, "", 0, nil, 0, false
	}
	// Read the head before the view so a concurrent commit cannot be skipped.
	head, err := h.leagueHead(r.Context(), league)
	if err != nil {
		writeUnavailable(w, "native read unavailable")
		return accountAdmission{}, "", 0, nil, 0, false
	}
	snap, _, _, err := h.loadInvalidationSnap(r.Context(), cache, league, head)
	if err != nil {
		http.Error(w, "native read refused", http.StatusForbidden)
		return accountAdmission{}, "", 0, nil, 0, false
	}
	if err := admitInvalidationRead(r.Context(), gate, league, gate.host.Principal, snap.records); err != nil {
		http.Error(w, "native read refused", http.StatusForbidden)
		return accountAdmission{}, "", 0, nil, 0, false
	}
	pin := h.pin(r.Context(), league)
	if pin.Err != nil {
		http.Error(w, "native read refused", http.StatusForbidden)
		return accountAdmission{}, "", 0, nil, 0, false
	}
	seated, err := leagueservice.JoinSeats{Store: pin.Store}.Seated(r.Context(), league)
	if err != nil {
		writeUnavailable(w, "native read unavailable")
		return accountAdmission{}, "", 0, nil, 0, false
	}
	return gate, device, head, snap, seated, true
}

// FUTURE-SEAM(stream): live push for new features rides this "changed for you" signal; it never
// carries event contents. See docs/architecture/future-seams.md.
// Each Handler owns its connection budget and one head watcher per league with open streams. No event
// history, ledger cursor or bearer is published. A slow consumer retains only its last observed view.
func (h Hosted) invalidationHandler(next http.Handler) http.Handler {
	return h.invalidationHandlerWithCache(next, newInvalidationCache())
}

func (h Hosted) invalidationHandlerWithCache(next http.Handler, cache *invalidationCache) http.Handler {
	budget := &streamBudget{devices: make(map[string]int), active: make(map[string]int)}
	watch := newLeagueWatch(h.leagueHead, headPollEvery)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != InvalidationPath {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		league := r.Header.Get("X-TWR-League")
		if !validInvalidationRequest(r) {
			http.Error(w, "invalid invalidation request", http.StatusBadRequest)
			return
		}
		setFailureLeague(r.Context(), league)
		if h.Store == nil || h.Leagues == nil || h.Sessions == nil || h.TOTP == nil || h.Worker == nil {
			writeUnavailable(w, "service unavailable")
			return
		}
		acquired := false
		var device string
		defer func() {
			releaseInvalidationSlot(budget, cache, league, device, acquired)
		}()
		gate, dev, head, snap, seated, ok := h.openInvalidationStream(w, r, cache, league)
		if !ok {
			return
		}
		device = dev
		lifetime, limited, err := gate.proofRemaining(r.Context(), league)
		if err != nil {
			http.Error(w, "native read refused", http.StatusForbidden)
			return
		}
		if !budget.acquire(league, device, seated) {
			http.Error(w, "too many streams", http.StatusTooManyRequests)
			return
		}
		acquired = true
		// Subscribing after the head read is safe: the watcher hands a new subscriber the newest head it
		// has seen, and any later commit reaches it on the next poll.
		news, unsubscribe := watch.subscribe(league) //nolint:contextcheck // the watcher outlives any one request

		defer unsubscribe()
		account := gate.host.Principal
		h.streamRecipientInvalidations(w, r, cache, gate, league, device, head, snap.revisionFor(account), news, proofLapse(lifetime, limited), account)
	})
}

// proofLapse fires when a privileged stream's recent-auth proof lapses; nil never fires. The timer is
// left to the runtime: an unreferenced timer is collected whether or not it fired.
func proofLapse(lifetime time.Duration, limited bool) <-chan time.Time {
	if !limited {
		return nil
	}
	return time.NewTimer(lifetime).C
}

func (h Hosted) streamRecipientInvalidations(w http.ResponseWriter, r *http.Request, cache *invalidationCache, gate accountAdmission, league, device string, head, revision int64, news <-chan headNews, lapse <-chan time.Time, account string) {
	w.Header().Set("Content-Type", "text/event-stream")
	public, unsubscribe := h.Publisher.subscribe(league)
	defer unsubscribe()
	controller := http.NewResponseController(w)
	var poll invalidationPoll
	poll = invalidationPoll{head: head, pendingHead: head, revision: revision,
		deadline: func(ctx context.Context) (time.Time, time.Time, bool) {
			_, next, ok, err := h.loadInvalidationSnap(ctx, cache, league, poll.pendingHead)
			return next, h.Store.Now(), ok && err == nil
		},
		now:         h.Store.Now,
		currentHead: func(ctx context.Context) (int64, error) { return h.leagueHead(ctx, league) },
		read: func(ctx context.Context) (int64, error) {
			snap, _, _, err := h.loadInvalidationSnap(ctx, cache, league, poll.pendingHead)
			if err != nil {
				return 0, err
			}
			if err := admitInvalidationRead(ctx, gate, league, account, snap.records); err != nil {
				return 0, err
			}
			return snap.revisionFor(account), nil
		},
		clock: func(passed, next time.Time) { h.Publisher.clockBoundary(league, passed, next) },
	}
	var previous []TopicVersion
	poll.emit = func() error {
		h.Publisher.ObserveView(account, league, poll.revision)
		if r.Header.Get("X-TWR-Invalidation") != "2" {
			return emitInvalidation(controller, w)
		}
		message := h.Publisher.Versions(account, league)
		current := message.Topics
		message.Topics = changedTopics(previous, current)
		previous = current
		return emitTopicInvalidation(controller, w, message)
	}
	// The deadline is taken before the first wake, so a deadline right after it still wakes the device.
	if next, _, ok := poll.deadline(r.Context()); ok {
		poll.next = next
	}
	if poll.emit() != nil {
		return
	}
	checkSession := func(ctx context.Context) error {
		_, err := h.Sessions.Check(ctx, accounts.RawSession{Bearer: device})
		if err != nil {
			return fmt.Errorf("stream session: %w", err)
		}
		return nil
	}
	streamInvalidations(r.Context(), controller, w, streamWakes{news: news, public: public, lapse: lapse, session: sessionCheckEvery}, &poll, checkSession)
}

// The global head is only a work gate; the authorized recipient token alone wakes peers.
// A deadline is an event too: when the clock passes the league's next public deadline
// (commissioner.ReadingEpoch) its readings change with no new entry, so every recipient is woken. Only
// public deadlines and kickoffs wake anyone: a private entry's time never does.
type invalidationPoll struct {
	head, pendingHead, revision int64
	emit                        func() error
	clock                       func(time.Time, time.Time)
	read                        func(context.Context) (int64, error)
	currentHead                 func(context.Context) (int64, error)
	deadline                    func(context.Context) (next, now time.Time, ok bool)
	now                         func() time.Time
	next                        time.Time
}

// changed reports whether this recipient's view moved, given the league head the watcher last saw.
func (p *invalidationPoll) changed(ctx context.Context, head int64) (bool, error) {
	p.pendingHead = head
	next, epochPassed := p.next, false
	if p.deadline != nil {
		upcoming, now, ok := p.deadline(ctx)
		epochPassed = !p.next.IsZero() && !now.Before(p.next)
		if ok {
			next = upcoming
		} else if epochPassed {
			next = time.Time{}
		}
	}
	if head == p.head {
		if epochPassed {
			if p.read != nil {
				rev, err := p.read(ctx)
				if err != nil {
					return false, fmt.Errorf("poll recipient view: %w", err)
				}
				p.revision = rev
			}
			if p.clock != nil {
				p.clock(p.next, next)
			}
		}
		p.next = next
		return epochPassed, nil
	}
	rev, err := p.read(ctx)
	if err != nil {
		return false, fmt.Errorf("poll recipient view: %w", err)
	}
	changed := rev != p.revision || epochPassed
	if epochPassed && p.clock != nil {
		p.clock(p.next, next)
	}
	p.head, p.revision = head, rev
	p.next = next
	return changed, nil
}

// untilDeadline is how long until the next public deadline; ok is false for an untimed league.
func (p *invalidationPoll) untilDeadline() (time.Duration, bool) {
	if p.next.IsZero() || p.now == nil {
		return 0, false
	}
	return max(p.next.Sub(p.now()), 0), true
}

// arm sets timer to fire at the next public deadline, or not at all for an untimed league.
func (p *invalidationPoll) arm(timer *time.Timer) {
	timer.Stop()
	if wait, ok := p.untilDeadline(); ok {
		timer.Reset(wait)
	}
}

// wake re-reads this recipient's view at head, emits if it moved and re-arms the deadline timer; false
// ends the stream.
func (p *invalidationPoll) wake(ctx context.Context, controller *http.ResponseController, w http.ResponseWriter, deadline *time.Timer, head int64) bool {
	changed, err := p.changed(ctx, head)
	p.arm(deadline)
	if err != nil || !changed {
		return err == nil
	}
	if p.emit != nil {
		return p.emit() == nil
	}
	return emitInvalidation(controller, w) == nil
}

// headPollEvery is the league watcher's cadence; one read per league, whatever the device count.
const headPollEvery = 250 * time.Millisecond

// sessionCheckEvery spaces one stream's session checks 2-4 s apart, jittered so a league's devices do
// not read in step. A revoked session therefore ends its stream within 4 s plus one check.
func sessionCheckEvery() time.Duration { return 2*time.Second + rand.N(2*time.Second) } //nolint:gosec // jitter, not a secret

// streamWakes are the per-stream signals besides the heartbeat: the league watcher's head news, the
// recent-auth lapse and the session check cadence.
type streamWakes struct {
	news    <-chan headNews
	public  <-chan struct{}
	lapse   <-chan time.Time
	session func() time.Duration
}

func streamInvalidations(ctx context.Context, controller *http.ResponseController, w http.ResponseWriter, wakes streamWakes, poll *invalidationPoll, checkSession func(context.Context) error) {
	session := time.NewTimer(wakes.session())
	defer session.Stop()
	// The heartbeat also refreshes the deadline, so a kickoff change with no commit is seen within 15 s.
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	deadline := time.NewTimer(time.Hour)
	defer deadline.Stop()
	poll.arm(deadline)
	wake := func(head int64) bool { return poll.wake(ctx, controller, w, deadline, head) }
	for {
		select {
		case <-ctx.Done():
			return
		case <-wakes.lapse:
			return
		case news := <-wakes.news:
			if !headWake(ctx, news, poll.head, checkSession) || !wake(news.head) {
				return
			}
		case <-wakes.public:
			if !poll.publicWake(ctx, checkSession) {
				return
			}
		case <-deadline.C:
			if !wake(poll.head) {
				return
			}
		case <-session.C:
			if checkSession(ctx) != nil {
				return
			}
			session.Reset(wakes.session())
		case <-heartbeat.C:
			if !poll.heartbeat(ctx, controller, w, deadline) {
				return
			}
		}
	}
}

// headWake reports whether a watcher reading lets the stream go on: a read error ends it, and a moved
// head checks the session at once.
func headWake(ctx context.Context, news headNews, head int64, checkSession func(context.Context) error) bool {
	return news.err == nil && (news.head == head || checkSession(ctx) == nil)
}

func keepalive(controller *http.ResponseController, w http.ResponseWriter) error {
	if err := controller.SetWriteDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		return fmt.Errorf("stream deadline: %w", err)
	}
	if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
		return fmt.Errorf("stream keepalive: %w", err)
	}
	if err := controller.Flush(); err != nil {
		return fmt.Errorf("flush keepalive: %w", err)
	}
	return nil
}

func emitInvalidation(controller *http.ResponseController, w http.ResponseWriter) error {
	if err := controller.SetWriteDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		return fmt.Errorf("stream deadline: %w", err)
	}
	if _, err := fmt.Fprint(w, "event: invalidate\ndata: {\"protocol\":1}\n\n"); err != nil {
		return fmt.Errorf("stream invalidation: %w", err)
	}
	if err := controller.Flush(); err != nil {
		return fmt.Errorf("flush invalidation: %w", err)
	}
	return nil
}

func (h Hosted) invalidationGate(w http.ResponseWriter, r *http.Request, league string) (accountAdmission, string) {
	session, proof, ok := h.invalidationSession(w, r)
	if !ok {
		return accountAdmission{}, ""
	}
	account, err := h.Sessions.Authenticate(r.Context(), session)
	if err != nil {
		h.sessionFailure(w, r, err)
		return accountAdmission{}, ""
	}
	setFailureAccount(r.Context(), account.ID)
	principal, err := account.Principal()
	if err != nil {
		http.Error(w, "session refused", http.StatusUnauthorized)
		return accountAdmission{}, ""
	}
	pin := h.pin(r.Context(), league)
	if pin.Err != nil {
		http.Error(w, "native read refused", http.StatusForbidden)
		return accountAdmission{}, ""
	}
	host := leagueservice.StoredHost{Store: pin.Store, Context: r.Context, Principal: string(principal), Registry: h.Registry}
	gate := accountAdmission{host: host, sessions: h.Sessions.Admission(session), totp: h.TOTP, proof: accounts.RecentAuth{Token: proof}}
	return gate, session.Bearer
}

func validInvalidationRequest(r *http.Request) bool {
	raw := RawNativeRequest{Protocol: 1, League: r.Header.Get("X-TWR-League")}
	version := r.Header.Get("X-TWR-Invalidation")
	return (version == "" || version == "2") && len(r.Header.Values("X-TWR-Invalidation")) <= 1 && r.TLS != nil && r.Method == http.MethodGet && r.ContentLength == 0 && r.Header.Get("Origin") == "" && r.URL.RawQuery == "" && raw.Validate() == nil
}

func emitTopicInvalidation(controller *http.ResponseController, w http.ResponseWriter, message Invalidation) error {
	body, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode invalidation: %w", err)
	}
	// Preserve the existing client scanner bound. Empty topics request a full authorized resync.
	if len(body) > 4000 {
		message.Topics = []TopicVersion{}
		body, err = json.Marshal(message)
		if err != nil {
			return fmt.Errorf("encode broad invalidation: %w", err)
		}
	}
	if err := controller.SetWriteDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		return fmt.Errorf("stream deadline: %w", err)
	}
	if _, err := fmt.Fprintf(w, "event: invalidate\ndata: %s\n\n", body); err != nil {
		return fmt.Errorf("stream invalidation: %w", err)
	}
	if err := controller.Flush(); err != nil {
		return fmt.Errorf("flush invalidation: %w", err)
	}
	return nil
}

func changedTopics(previous, current []TopicVersion) []TopicVersion {
	changed := []TopicVersion{}
	for _, topic := range current {
		if !slices.Contains(previous, topic) {
			changed = append(changed, topic)
		}
	}
	return changed
}

func (p *invalidationPoll) publicWake(ctx context.Context, checkSession func(context.Context) error) bool {
	if checkSession(ctx) != nil {
		return false
	}
	head := p.head
	if p.currentHead != nil {
		latest, err := p.currentHead(ctx)
		if err != nil {
			return false
		}
		head = latest
	}
	// Read admission again against the live head: a public publication cannot grant private access.
	p.pendingHead = head
	rev, err := p.read(ctx)
	if err != nil {
		return false
	}
	p.head, p.revision = head, rev
	return p.emit == nil || p.emit() == nil
}

func (p *invalidationPoll) heartbeat(ctx context.Context, controller *http.ResponseController, w http.ResponseWriter, deadline *time.Timer) bool {
	return p.wake(ctx, controller, w, deadline, p.head) && keepalive(controller, w) == nil
}

// invalidationSession is the stream's session and recent-auth proof: a browser's own cookie (same host,
// no Origin, no cross-site fetch, no Authorization beside it, the proof kept server-side as for browser
// reads) or a desktop's bearer. !ok means the refusal was written.
func (h Hosted) invalidationSession(w http.ResponseWriter, r *http.Request) (accounts.RawSession, string, bool) {
	if cookie, has, valid := browserSessionCookie(r); has {
		if !h.ownBrowserOrigin(r) || !valid || len(r.Header.Values("Authorization")) != 0 {
			http.Error(w, "browser session refused", http.StatusForbidden)
			return accounts.RawSession{}, "", false
		}
		return accounts.RawSession{Bearer: cookie}, h.appAuth.recent(cookie), true
	}
	authorization := r.Header.Get("Authorization")
	if len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(authorization, "Bearer ") {
		http.Error(w, "session required", http.StatusUnauthorized)
		return accounts.RawSession{}, "", false
	}
	return accounts.RawSession{Bearer: strings.TrimPrefix(authorization, "Bearer ")}, r.Header.Get("X-TWR-Recent-Auth"), true
}
