package serverhttp

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/accounts"
	catalog "github.com/secureprospective/TheWarRoom/internal/commandcatalog"
	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
	"github.com/secureprospective/TheWarRoom/internal/mflmirror"
	"github.com/secureprospective/TheWarRoom/internal/serverhttp/landing"
	"github.com/secureprospective/TheWarRoom/internal/serverversion"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
	"github.com/secureprospective/TheWarRoom/internal/store/personal"
)

const (
	PeoplePath            = "/v1/native/people"
	LoginPath             = "/v1/auth/login"
	LedgerPath            = "/v1/native/ledger"
	PreviewPath           = "/v1/native/preview"
	ExecutePath           = "/v1/native/execute"
	DispatchPath          = "/v1/native/dispatch"
	AccountPreferencePath = "/v1/account/preferences"
	LineupPath            = "/v1/native/lineup/set"
	PickPath              = "/v1/native/draft/pick"
)

// Hosted has no fixture fallback. Accounts live in the sign-in file and history in the league
// file; every write that withdraws a credential reserves the league writer first (the accounts store's
// commit fence), so revocation cannot commit between transaction admission and ledger append.
type Hosted struct {
	now       func() time.Time
	Publisher *Publisher
	// LiveGames is the server's shared NFL scoreboard (public data) behind nfl.games.read; nil reads empty.
	LiveGames *leagueservice.LiveGames
	// InjuryFeed reads the latest validated public NFL injury report from reference storage.
	InjuryFeed leagueservice.NFLInjuryFeedSource
	// News caches public ESPN league news, player news, and player bios.
	News *leagueservice.NewsService
	// Photos serves GET /headshot/<mfl id> from the server photo cache; nil means no photos (404).
	Photos http.Handler
	// FootballDigest and Football are the server's pin (-football); Pins, when set, answers each league's
	// own store and pin, and an unpinned league gets the server's.
	FootballDigest string
	Football       *history.PinnedFootball
	Pins           func(ctx context.Context, league string) LeaguePin
	// WriteAdmission guards league writes and SignInAdmission guards sign-in writes: each follows its
	// own file's off-site backup, so one file falling behind pauses only its own kind of change.
	WriteAdmission  func() error
	SignInAdmission func() error
	// LeagueAdmission, when set, guards each league's own reads and writes (one file per league).
	// BackupLeague is the manual recovery action and deliberately runs despite a stale backup guard.
	LeagueAdmission func(league string) error
	BackupLeague    leagueservice.BackupRunner
	Tokens          *accounts.TokenService
	Confirmations   *Confirmations
	Store           *history.Store
	// Leagues finds the store holding a league; league heads and the due worker read through it.
	Leagues            history.LeagueResolver
	Sessions           *accounts.SessionService
	AccountPreferences accounts.PreferenceRepository
	TOTP               *accounts.TOTPService
	Enrollment         *accounts.EnrollmentService
	Passwords          *accounts.Service
	Join               *accounts.JoinService
	Recovery           *accounts.RecoveryService
	Worker             *leagueservice.DueWorker
	Registry           string
	// Replies caches league-state readings per head and reading epoch; nil reads every request afresh.
	Replies  *ReplyCache
	Requests *RequestTally
	// TrustedProxy is the loopback address of a cloudflared hop; the zero address trusts none.
	TrustedProxy netip.Addr
	// PublicHost is the one configured external HTTPS hostname allowed to use the browser app.
	PublicHost string
	// ErrorLog records one structured slog line per server error code; nil uses slog.Default().
	ErrorLog    *slog.Logger
	appAuth     *browserSessionAuth
	workflows   catalog.WorkflowCatalog
	gzipWriters *sync.Pool
}

func (h Hosted) Handler() http.Handler {
	h.workflows = catalog.NewWorkflowCatalog()
	h.gzipWriters = &sync.Pool{}
	// Tests may omit the publisher; production supplies the shared instance.
	if h.Publisher == nil {
		h.Publisher = NewPublisher()
	}
	if h.appAuth == nil {
		h.appAuth = newBrowserSessionAuth()
	}
	chain := resourceLimitsWithOrigin(
		versionGate(h.invalidationHandler(h.backupAdmission(http.HandlerFunc(h.serveHTTP)))),
		h.TrustedProxy, h.originAdmissible, h.sessionOriginRequired,
	)
	return h.withErrorCodes(chain)
}

func (h Hosted) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.Store == nil || h.Sessions == nil || h.TOTP == nil || h.Enrollment == nil || h.Worker == nil {
		writeUnavailable(w, "account service unavailable")
		return
	}
	if r.TLS == nil {
		http.Error(w, "request refused", http.StatusBadRequest)
		return
	}
	if !h.originAdmissible(r) {
		status := http.StatusBadRequest
		if h.sessionOriginRequired(r) {
			status = http.StatusForbidden
		}
		http.Error(w, "request refused", status)
		return
	}
	// The landing page ignores its query: shared links arrive with tracking parameters.
	if landing.Has(r.URL.Path) {
		landing.Serve(w, r)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "request refused", http.StatusBadRequest)
		return
	}
	if appRoute(r.URL.Path) {
		if !validPublicHost(h.PublicHost) || r.Host != h.PublicHost {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == AppSessionPath {
			h.appSession(w, r)
			return
		}
		webAppHandler().ServeHTTP(w, r)
		return
	}
	h.route(w, r)
}

func (h Hosted) route(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, PhotoPathPrefix) {
		h.photo(w, r)
		return
	}
	switch r.URL.Path {
	case RecoveryPath:
		h.recoverAccount(w, r)
	case RecoveryCodesPath:
		h.printRecoveryCodes(w, r)
	case EnrollmentPath:
		EnrollmentHandler(h.Enrollment).ServeHTTP(w, r)
	case PasswordPagePath:
		h.passwordPage(w, r)
	case PasswordChangePath:
		h.changePassword(w, r)
	case JoinPagePath:
		h.joinPage(w, r)
	case JoinFranchisesPath, JoinClaimPath:
		h.join(w, r)
	case TOTPBeginPath, TOTPConfirmPath, TOTPStepUpPath:
		h.authenticator(w, r)
	case AgentTokenPath, AgentTokenRevokePath:
		h.agentToken(w, r)
	case RevokePath:
		h.revoke(w, r)
	case LoginPath:
		h.login(w, r)
	case DispatchPath:
		// An older twr sends league changes here; the 426 envelope is what every client version shows as "update".
		writeUpdateRequired(w, serverversion.App, catalogUpdate)
	case LedgerPath, PeoplePath, PreviewPath, ExecutePath, LineupPath, PickPath, ConfirmPath, WorkflowPath,
		AccountPreferencePath:
		h.native(w, r)
	default:
		http.NotFound(w, r)
	}
}

// RawLogin deliberately decodes passwords only at this HTTPS boundary; domain credentials
// omit passwords from JSON. No account ID, principal, role or admission time is accepted.
type RawLogin struct {
	Protocol int    `json:"protocol"`
	Username string `json:"username"`
	Password string `json:"password"`
	Device   string `json:"device"`
}

func (r RawLogin) String() string   { return "[login redacted]" }
func (r RawLogin) GoString() string { return r.String() }
func (r RawLogin) Validate() error {
	if r.Protocol != 1 || !accounts.ValidDeviceName(r.Device) {
		return fmt.Errorf("invalid login")
	}
	if err := (accounts.RawCredentials{Username: r.Username, Password: r.Password}).Validate(); err != nil {
		return fmt.Errorf("login credentials: %w", err)
	}
	return nil
}

func (h Hosted) login(w http.ResponseWriter, r *http.Request) {
	var raw RawLogin
	if r.Method != http.MethodPost || decodeHosted(w, r, &raw) != nil || raw.Validate() != nil {
		http.Error(w, "invalid login request", http.StatusBadRequest)
		return
	}
	session, err := h.Sessions.Login(r.Context(), accounts.RawCredentials{Username: raw.Username, Password: raw.Password}, raw.Device)
	if passwordBusy(w, r, err) {
		return
	}
	if err != nil {
		h.failure(w, h.SignInAdmission, "login refused", http.StatusUnauthorized)
		return
	}
	// The bearer crosses HTTPS only here. DeviceSession itself remains redacted.
	writeHosted(w, LoginResponse{1, session.Bearer, session})
}

type RawNativeRequest struct {
	Workflow *RawWorkflow                 `json:"workflow,omitempty"`
	Protocol int                          `json:"protocol"`
	League   string                       `json:"league,omitempty"`
	Command  *commissioner.RawCommand     `json:"command,omitempty"`
	Pick     *commissioner.DraftPickInput `json:"pick,omitempty"`
	TokenID  string                       `json:"tokenId,omitempty"`
}

func (r RawNativeRequest) Validate() error {
	_, err := r.validatedLeague(catalog.WorkflowCatalog{})
	return err
}

func (r RawNativeRequest) validatedLeague(workflows catalog.WorkflowCatalog) (string, error) {
	if r.Protocol != 1 {
		return "", fmt.Errorf("unsupported protocol")
	}
	if r.Workflow != nil {
		if r.Command != nil || r.Pick != nil || r.League+r.TokenID != "" {
			return "", fmt.Errorf("send only a workflow")
		}
		//nolint:wrapcheck // Preserve the catalog-owned workflow refusal text.
		return workflows.League(*r.Workflow)
	}
	if r.Pick != nil {
		return r.Pick.League, r.validatePick()
	}
	if r.Command == nil {
		if !strings.HasPrefix(r.League, "native.") || len(r.League) <= len("native.") || len(r.League) > 128 {
			return "", fmt.Errorf("invalid league")
		}
		return r.League, nil
	}
	if r.League != "" {
		return "", fmt.Errorf("choose command or league")
	}
	if err := r.Command.ValidatePreview(); err != nil {
		return "", fmt.Errorf("invalid command: %w", err)
	}
	return r.Command.League, nil
}

func (r RawNativeRequest) validatePick() error {
	if r.Command != nil || r.League != "" || r.TokenID != "" {
		return fmt.Errorf("send only a draft pick")
	}
	if err := r.Pick.Validate(); err != nil {
		return fmt.Errorf("rookie pick input: %w", err)
	}
	return nil
}

func (h Hosted) native(w http.ResponseWriter, r *http.Request) {
	auth, ok := h.authenticateNative(w, r)
	if !ok {
		return
	}
	rawSession, account, authenticationErr := auth.raw, auth.account, auth.agent
	var raw RawNativeRequest
	league, ok := h.decodeNative(w, r, &raw)
	if !ok {
		http.Error(w, "invalid native request", http.StatusBadRequest)
		return
	}
	recordNativeFailureMeta(r.Context(), raw, league)
	if authenticationErr != nil {
		h.agent(w, r, rawSession, raw, league)
		return
	}
	if raw.Workflow != nil && catalog.IsAccountWorkflow(raw.Workflow.Command) {
		h.accountWorkflow(w, r, account.ID, *raw.Workflow)
		return
	}
	principal, err := account.Principal()
	if err != nil {
		h.writeFailure(w, r, "session refused", http.StatusUnauthorized)
		return
	}
	ctx := h.requestContext(r.Context(), raw, league, string(principal))
	r = r.WithContext(ctx)
	backupNow := raw.Workflow != nil && raw.Workflow.Command == leagueservice.BackupNowCommand
	pin, ok := h.admitLeague(ctx, w, league, backupNow)
	if !ok {
		return
	}
	host := leagueservice.StoredHost{Store: pin.Store, Context: r.Context, Principal: string(principal), Registry: h.Registry, Personal: pin.Personal, Mirror: pin.Mirror, Fetcher: pin.MFL}
	gate := accountAdmission{host: host, accounts: h.Sessions, sessions: h.Sessions.Admission(rawSession), totp: h.TOTP, proof: accounts.RecentAuth{Token: r.Header.Get("X-TWR-Recent-Auth")}}
	if r.URL.Path == ConfirmPath {
		h.confirm(w, r, gate, raw)
		return
	}
	workflowHost, err := workflowHost(host, raw, pin)
	if err != nil {
		writeUnavailable(w, "football reference unavailable")
		return
	}
	service := leagueservice.NewHosted(h.Worker.Host(workflowHost), gate).
		WithLiveGames(h.LiveGames).WithNFLInjuryFeed(h.InjuryFeed).WithNews(h.News).
		WithBackupRunner(h.BackupLeague).WithProblemReportStore(pin.Store)
	h.dispatch(w, r, service, raw, league)
}

// nativeAuth is who a native request's bearer is: an owner session, or an agent token when agent holds
// the reason the bearer was not a session.
type nativeAuth struct {
	raw     accounts.RawSession
	account accounts.Account
	agent   error
}

// authenticateNative reads the request's bearer as an owner session or, failing that, an agent token;
// !ok means the refusal was written.
func (h Hosted) authenticateNative(w http.ResponseWriter, r *http.Request) (nativeAuth, bool) {
	authorization := r.Header.Values("Authorization")
	cookieValue, hasCookie, validCookie := browserSessionCookie(r)
	if hasCookie {
		if !h.ownBrowserOrigin(r) || !validCookie || len(authorization) != 0 {
			http.Error(w, "browser session refused", http.StatusForbidden)
			return nativeAuth{}, false
		}
		rawSession := accounts.RawSession{Bearer: cookieValue}
		account, err := h.Sessions.Authenticate(r.Context(), rawSession)
		if err != nil {
			h.sessionFailure(w, r, err)
			return nativeAuth{raw: rawSession}, false
		}
		setFailureAccount(r.Context(), account.ID)
		if proof := h.appAuth.recent(rawSession.Bearer); proof != "" {
			r.Header.Set("X-TWR-Recent-Auth", proof)
		} else {
			r.Header.Del("X-TWR-Recent-Auth")
		}
		return nativeAuth{raw: rawSession, account: account}, true
	}
	if len(r.Header.Values("Origin")) != 0 {
		http.Error(w, "browser session required", http.StatusForbidden)
		return nativeAuth{}, false
	}
	rawSession := accounts.RawSession{Bearer: strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")}
	if len(authorization) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		http.Error(w, "session required", http.StatusUnauthorized)
		return nativeAuth{raw: rawSession}, false
	}
	account, authenticationErr := h.Sessions.Authenticate(r.Context(), rawSession)
	if authenticationErr == nil {
		setFailureAccount(r.Context(), account.ID)
		return nativeAuth{raw: rawSession, account: account}, true
	}
	if !sessionRefused(authenticationErr) || h.Tokens == nil {
		h.sessionFailure(w, r, authenticationErr)
		return nativeAuth{raw: rawSession}, false
	}
	token, err := h.Tokens.Authenticate(r.Context(), rawSession)
	if err != nil {
		h.sessionFailure(w, r, err)
		return nativeAuth{raw: rawSession}, false
	}
	setFailureAccount(r.Context(), token.Account.ID)
	return nativeAuth{raw: rawSession, agent: authenticationErr}, true
}

// requestContext carries what the rest of the request reads: the football the workflow names, who
// asks, and the league's pin, fixed once for the whole request.
func (h Hosted) requestContext(ctx context.Context, raw RawNativeRequest, league, principal string) context.Context {
	ctx = h.withRequestPin(withReplyPrincipal(ctx, principal), league)
	if raw.Workflow != nil {
		ctx = leagueservice.WithFootballDigest(ctx, workflowFootball(*raw.Workflow, h.pinFor(ctx, league)))
	}
	if raw.Pick != nil {
		// A pick names no evidence the owner reviewed, so it is judged by the league's own pinned football,
		// the same evidence its draft reading shows.
		ctx = leagueservice.WithFootballDigest(ctx, h.pinFor(ctx, league).Digest)
	}
	return ctx
}

// admitLeague is the request's league pin, refused when the server does not hold the league or when
// the league's own backup has fallen behind (LeagueAdmission).
func (h Hosted) admitLeague(ctx context.Context, w http.ResponseWriter, league string,
	allowBackup bool) (LeaguePin, bool) {
	pin := h.pinFor(ctx, league)
	if pin.Err != nil {
		http.Error(w, "league access unavailable", http.StatusForbidden)
		return pin, false
	}
	if h.LeagueAdmission != nil && !allowBackup {
		if err := h.LeagueAdmission(league); err != nil {
			writeUnavailable(w, err.Error())
			return pin, false
		}
	}
	return pin, true
}

// decodeNative logs why a request was refused (never its body): an old app copy sending a shape
// this server no longer reads otherwise shows only "400, no command" in the error log.
func (h Hosted) decodeNative(w http.ResponseWriter, r *http.Request, raw *RawNativeRequest) (string, bool) {
	if r.Method != http.MethodPost {
		return "", false
	}
	if err := decodeHosted(w, r, raw); err != nil {
		log.Printf("native request refused: %v", err)
		return "", false
	}
	league, err := raw.validatedLeague(h.workflows)
	if err != nil {
		named := ""
		if raw.Workflow != nil {
			named = fmt.Sprintf(" (workflow %q, mode %q)", raw.Workflow.Command, raw.Workflow.Mode)
		}
		log.Printf("native request refused%s: %v", named, err)
		return "", false
	}
	return league, raw.matchesPath(r.URL.Path)
}

// LeaguePin is the store a league is served from and the football evidence it is pinned to. Missing
// means the league is pinned to Digest but this server does not hold that evidence (a restore whose
// football reference backup was older than its league backup): the store then has no football at
// all, so readings that need football say so, and changes wait until the evidence is back.
type LeaguePin struct {
	Store    *history.Store
	Personal *personal.Store
	Mirror   *mflmirror.Store
	MFL      mflmirror.Source
	Football *history.PinnedFootball
	Digest   string
	Missing  bool
	// Err says the server cannot serve the league at all (it does not hold it); Store is then nil.
	Err error
}

// cacheKey tells a reading made without the league's football apart from one made with it.
func (p LeaguePin) cacheKey() string {
	if p.Missing {
		return p.Digest + "!missing"
	}
	return p.Digest
}

// pin is league's store and football pin; without Pins every league has the server's.
func (h Hosted) pin(ctx context.Context, league string) LeaguePin {
	if h.Pins != nil && league != "" {
		return h.Pins(ctx, league)
	}
	return LeaguePin{Store: h.Store, Football: h.Football, Digest: h.FootballDigest}
}

type requestPinKey struct{}

type requestPin struct {
	league string
	pin    LeaguePin
}

// withRequestPin fixes league's pin for the rest of one request, so a pin changed while it runs
// cannot give it two different football selections.
func (h Hosted) withRequestPin(ctx context.Context, league string) context.Context {
	return context.WithValue(ctx, requestPinKey{}, requestPin{league: league, pin: h.pin(ctx, league)})
}

// pinFor is league's pin as this request first read it.
func (h Hosted) pinFor(ctx context.Context, league string) LeaguePin {
	if held, ok := ctx.Value(requestPinKey{}).(requestPin); ok && held.league == league {
		return held.pin
	}
	return h.pin(ctx, league)
}

// workflowHost pins a workflow or rookie-pick request to its league's football evidence. A league whose
// evidence is missing is served without football: its readings say what they cannot show, and workflow
// refuses its changes.
func workflowHost(host leagueservice.Host, raw RawNativeRequest, pin LeaguePin) (leagueservice.Host, error) {
	if (raw.Workflow != nil || raw.Pick != nil) && pin.Digest != "" && !pin.Missing {
		pinned, err := leagueservice.WithPinnedFootball(host, pin.Football)
		if err != nil {
			return nil, fmt.Errorf("select workflow evidence: %w", err)
		}
		return pinned, nil
	}
	return host, nil
}

const catalogUpdate = "League changes now go through the league catalog: update twr to the latest version, then run it again."

func (h Hosted) dispatch(w http.ResponseWriter, r *http.Request, service *leagueservice.Service, raw RawNativeRequest, league string) {
	if raw.Workflow != nil {
		h.workflow(w, r, service, *raw.Workflow, league)
		return
	}
	switch r.URL.Path {
	case LineupPath, PickPath:
		h.dispatchOwner(w, r, service, raw)
	case PeoplePath:
		//nolint:contextcheck // The request-scoped StoredHost supplies r.Context to the existing reading API.
		h.cachedReading(w, r, service, raw.League, func() ([]byte, error) {
			return encodeReading(service.TargetCommissionerPeople(raw.League))
		})
	case LedgerPath:
		//nolint:contextcheck // The request-scoped StoredHost supplies r.Context to the existing reading API.
		h.cachedReading(w, r, service, raw.League, func() ([]byte, error) {
			return encodeReading(service.TargetCommissionerLedger(raw.League))
		})
	case PreviewPath:
		//nolint:contextcheck // The request-scoped StoredHost supplies r.Context to the existing preview API.
		preview, err := service.Preview(*raw.Command)
		if err != nil {
			var unknown unknownRoleTarget
			if errors.As(err, &unknown) {
				http.Error(w, unknown.Error(), http.StatusConflict)
				return
			}
			http.Error(w, "native preview refused", http.StatusForbidden)
			return
		}
		writeHosted(w, preview)
	case ExecutePath:
		receipt, err := service.Execute(r.Context(), *raw.Command)
		if err != nil {
			var unknown unknownRoleTarget
			if errors.As(err, &unknown) {
				h.writeFailure(w, r, unknown.Error(), http.StatusConflict)
				return
			}
			var refusal *commissioner.Refusal
			if errors.As(err, &refusal) {
				if !refusal.PermissionDenied() {
					h.writeFailure(w, r, refusal.Reason(), http.StatusConflict)
					return
				}
			} else {
				log.Printf("native execute failed unexpectedly (%T)", err)
			}
			h.writeFailure(w, r, "native change refused; reread before retrying", http.StatusConflict)
			return
		}
		writeHosted(w, receipt)
	}
}

// cachedReading answers a people or ledger reading, from the reply cache when it holds one.
func (h Hosted) cachedReading(w http.ResponseWriter, r *http.Request, service *leagueservice.Service, league string, read func() ([]byte, error)) {
	scope, err := h.replyScope(r.Context(), service, r.URL.Path, league, nil, "")
	if err != nil {
		http.Error(w, "native read refused", http.StatusForbidden)
		return
	}
	body, err := scope.reply(read)
	if err != nil {
		http.Error(w, "native read refused", http.StatusForbidden)
		return
	}
	h.writeReading(w, r, body)
}

type accountAdmission struct {
	host     leagueservice.StoredHost
	sessions commissioner.CredentialAdmission
	accounts *accounts.SessionService
	totp     *accounts.TOTPService
	proof    accounts.RecentAuth
}

// proofRemaining is how long this account's admission to league lasts: until its recent-auth proof
// lapses for a commissioner or deputy; limited is false for anyone whose access needs no proof.
func (a accountAdmission) proofRemaining(ctx context.Context, league string) (time.Duration, bool, error) {
	records, err := a.host.CommissionerRecords(ctx, league)
	if err != nil {
		return 0, false, fmt.Errorf("admission records: %w", err)
	}
	if len(records) == 0 {
		return 0, false, fmt.Errorf("league access unavailable")
	}
	policy, err := commissioner.GovernanceState(records)
	if err != nil {
		return 0, false, fmt.Errorf("league policy: %w", err)
	}
	principal := governance.Principal(commissioner.PrincipalFor(records, a.host.Principal))
	//nolint:wrapcheck // the account service names the refusal
	return a.totp.PrivilegedRemaining(ctx, policy, principal, a.proof)
}

func (a accountAdmission) Admit(ctx context.Context, access commissioner.Access) error {
	if a.sessions == nil || a.totp == nil {
		return accounts.ErrSessionRefused
	}
	if err := a.sessions.Admit(ctx, access); err != nil {
		return fmt.Errorf("session admission: %w", err)
	}
	records := access.Records
	if records == nil {
		var err error
		records, err = a.host.CommissionerRecords(ctx, access.League)
		if err != nil {
			return fmt.Errorf("admission records: %w", err)
		}
	}
	// League creation and bootstrap authority remain local, never implicit host grants.
	if len(records) == 0 {
		return fmt.Errorf("league access unavailable")
	}
	policy, err := commissioner.GovernanceState(records)
	if err != nil {
		return fmt.Errorf("league policy: %w", err)
	}
	principal := governance.Principal(commissioner.PrincipalFor(records, access.Principal))
	if commissionerPower(access, policy, principal) {
		if err := a.totp.CheckPrivileged(ctx, policy, principal, a.proof); err != nil {
			return fmt.Errorf("privileged authentication: %w", err)
		}
	}
	if err := admitLeagueAccess(access, policy, principal, records); err != nil {
		return err
	}
	if access.Raw.Command == "commish.role.grant" && access.Raw.Args.People != nil {
		return a.checkRoleTarget(ctx, access.Raw.Args.People.Principal)
	}
	return nil
}

// commissionerPower reports whether this access uses commissioner powers, so a commissioner's recent
// authenticator proof is needed (ADR 0009). An owner of a team reading what every member reads, or acting
// for the team they own, needs only their session; a read that shows commissioners more, an action for a
// team they do not own (a caretaker seat included), and everything else needs the proof. Authorization
// still runs after this for every access.
func commissionerPower(access commissioner.Access, policy governance.State, principal governance.Principal) bool {
	if !policy.OwnsAFranchise(principal) {
		return true
	}
	if access.Mode == "read" {
		// Any owner may read their own team's lineup; other teams' unset lineups are a commissioner view.
		if access.Operation == "lineup.read" {
			f, ok := policy.Franchise(governance.FranchiseID(access.Franchise))
			return access.Franchise == "" || !ok || f.Seat != principal
		}
		return commissionerReading(access.Operation)
	}
	// A change dated other than now (a backdated cut or reserve) is checked under the commissioner's role
	// later in the write, so it is a commissioner power even on their own team.
	if e := access.Raw.Effective; e != "" && e != "now" {
		return true
	}
	var franchise string
	switch {
	case privateOwnerPersonalOperation(access.Operation):
		franchise = access.Franchise
	case access.DraftPick != nil:
		franchise = access.DraftPick.Franchise
	default:
		franchise = commissioner.OwnerActionFranchise(access.Raw)
	}
	f, ok := policy.Franchise(governance.FranchiseID(franchise))
	return franchise == "" || !ok || f.Seat != principal
}

// commissionerReading names the readings that keep the authenticator proof (inventory 2026-11-30, ADR 0009):
// every commish.* reading except the few that read the same for everyone, and the other readings that show
// a commissioner more than an owner. stats.queue.read is kept until its "statistics.manage" label is
// settled. A new commish.* reading keeps the proof until it is listed here as the same for everyone.
func commissionerReading(operation string) bool {
	switch operation {
	case "commish.rules.read", "commish.rules.preset.read", "commish.corrections.read", "commish.notices.read",
		"commish.controls.read", "commish.leagues.read", "commish.actor.read":
		return false
	case "lineup.read", "franchise.moves.history.read", "stats.queue.read":
		return true
	}
	return strings.HasPrefix(operation, "commish.")
}

type unknownRoleTarget struct{}

func (unknownRoleTarget) Error() string { return "No account on this server matches that person" }

func (a accountAdmission) checkRoleTarget(ctx context.Context, target string) error {
	id := strings.TrimPrefix(target, "acct.")
	canonical, err := governance.AccountPrincipal(id)
	if err != nil || string(canonical) != target {
		return unknownRoleTarget{}
	}
	if a.accounts == nil {
		return fmt.Errorf("account service unavailable")
	}
	exists, err := a.accounts.AccountExists(ctx, id)
	if err != nil {
		return fmt.Errorf("check role target: %w", err)
	}
	if !exists {
		return unknownRoleTarget{}
	}
	return nil
}

func backupAccess(records []commissioner.Record, principal governance.Principal) error {
	if err := commissioner.RequireCommissionerOrCo(records, string(principal)); err != nil {
		return fmt.Errorf("backup permission: %w", err)
	}
	return nil
}

func admitLeagueAccess(access commissioner.Access, policy governance.State, principal governance.Principal, records []commissioner.Record) error {
	if access.Operation == commissioner.ProblemReportCreate {
		return admitProblemReport(access, policy, principal, records)
	}
	if privateOwnerPersonalOperation(access.Operation) {
		seat, ok := policy.Franchise(governance.FranchiseID(access.Franchise))
		if !ok || seat.Seat != principal {
			return fmt.Errorf("private owner data requires its seated franchise owner")
		}
		return nil
	}
	if access.Mode == "read" {
		if !hostedMember(policy, principal, records) {
			return fmt.Errorf("league membership required")
		}
		return nil
	}
	if access.Operation == leagueservice.BackupNowCommand {
		return backupAccess(records, principal)
	}
	if access.DraftPick != nil {
		if !policy.HoldsSeat(governance.FranchiseID(access.DraftPick.Franchise), principal) {
			return fmt.Errorf("only a seated owner or caretaker may pick")
		}
		return nil
	}
	if access.Raw.Command == commissioner.DraftPick && access.Raw.Args.Draft != nil && access.Raw.Args.Draft.Pick != nil {
		if !policy.HoldsSeat(governance.FranchiseID(access.Raw.Args.Draft.Pick.Franchise), principal) {
			return fmt.Errorf("only a seated owner or caretaker may pick")
		}
		return nil
	}
	if _, err := commissioner.AuthorizeRecords(access.Raw, access.Principal, records); err != nil {
		return fmt.Errorf("current league permission: %w", err)
	}
	return nil
}

func decodeHosted[T RawRecoveryRequest | RawRecoveryCodesRequest | RawRevoke | RawLogin | RawBrowserLogin | RawNativeRequest | RawAuthenticator | RawAgentTokenRequest | RawPasswordChangeRequest](w http.ResponseWriter, r *http.Request, raw *T) error {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(raw); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("request must contain one JSON object")
	}
	return nil
}

// LoginResponse carries the device secret only in the successful HTTPS login reply.
type LoginResponse struct {
	Protocol int                    `json:"protocol"`
	Bearer   string                 `json:"bearer"`
	Session  accounts.DeviceSession `json:"session"`
}

func (r LoginResponse) String() string   { return "[login response redacted]" }
func (r LoginResponse) GoString() string { return r.String() }

type hostedBody interface {
	RecoveryResponse | RecoveryCodesResponse | PasswordChangeResponse | RevokeResponse | commissioner.People | commissioner.Ledger | commissioner.Preview | commissioner.Receipt | LoginResponse | BrowserSessionResponse | AuthenticatorResponse | ConfirmationResponse | AgentTokenResponse | WorkflowResponse
}

func writeHosted[T hostedBody](w http.ResponseWriter, body T) {
	encoded, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "response unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(encoded); err != nil {
		return
	}
}

// writeHostedReading is writeHosted for league readings, which may be compressed (writeReading).
func (h Hosted) writeHostedReading(w http.ResponseWriter, r *http.Request, body WorkflowResponse) {
	encoded, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "response unavailable", http.StatusInternalServerError)
		return
	}
	h.writeReading(w, r, encoded)
}

// ServeHosted never registers fixture routes or manufactures a principal.
// Exposure remains loopback-only until the deployment boundary is established.
func ServeHosted(ctx context.Context, listener net.Listener, certificate tls.Certificate, hosted Hosted) error {
	return serveFixture(ctx, listener, certificate, hosted.Handler())
}

func privateOwnerPersonalOperation(operation string) bool {
	if privateTradeDraftOperation(operation) || privateMflMovesOperation(operation) {
		return true
	}
	switch operation {
	case leagueservice.PlayerNoteRead, leagueservice.PlayerNoteSet, leagueservice.PlayerWatchRead,
		leagueservice.PlayerWatchSet, leagueservice.PlayerWatchOrder, leagueservice.WhatIfStackRead,
		leagueservice.ContractDecisionsRead, "draft.queue.read", "draft.queue.set":
		return true
	default:
		return false
	}
}

func privateMflMovesOperation(operation string) bool {
	switch operation {
	case leagueservice.MflMovesRefresh, leagueservice.MflMovesTeamsRead, leagueservice.MflMovesTeamSet,
		leagueservice.MflMovesRosterRead, leagueservice.MflMovesPoolRead, leagueservice.MflMovesBidCheck,
		leagueservice.MflMovesLineupCheck, leagueservice.MflMovesPlanSave, leagueservice.MflMovesPlansRead,
		leagueservice.MflMovesPlanLink, leagueservice.MflMovesPlanDone, leagueservice.MflMovesPlanWithdraw:
		return true
	default:
		return false
	}
}

func privateTradeDraftOperation(operation string) bool {
	switch operation {
	case leagueservice.TradeDraftRead, leagueservice.TradeDraftSave, leagueservice.TradeDraftDelete:
		return true
	default:
		return false
	}
}

func admitProblemReport(access commissioner.Access, policy governance.State, principal governance.Principal,
	records []commissioner.Record) error {
	if access.Mode != "execute" || !commissioner.IsLeagueMember(policy, string(principal), records) {
		return fmt.Errorf("league membership required")
	}
	return nil
}

func (r RawNativeRequest) matchesPath(path string) bool {
	if r.Workflow != nil {
		if catalog.IsAccountWorkflow(r.Workflow.Command) {
			return path == AccountPreferencePath
		}
		return path == WorkflowPath
	}
	if path == WorkflowPath || path == AccountPreferencePath {
		return false
	}
	if (path == LedgerPath || path == PeoplePath) != (r.Command == nil && r.Pick == nil) {
		return false
	}
	if (path == PickPath) != (r.Pick != nil) {
		return false
	}
	return r.TokenID == "" || path == ConfirmPath
}

func (h Hosted) dispatchOwner(w http.ResponseWriter, r *http.Request, service *leagueservice.Service, raw RawNativeRequest) {
	var receipt commissioner.Receipt
	var err error
	if r.URL.Path == PickPath {
		receipt, err = service.Pick(r.Context(), *raw.Pick)
	} else {
		receipt, err = service.SetLineup(r.Context(), *raw.Command)
	}
	if err != nil {
		h.writeFailure(w, r, "owner action refused", http.StatusConflict)
		return
	}
	writeHosted(w, receipt)
}

func hostedMember(policy governance.State, principal governance.Principal, records []commissioner.Record) bool {
	return commissioner.IsLeagueMember(policy, string(principal), records)
}

func (h Hosted) backupAdmission(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.TLS != nil && h.originAdmissible(r) && r.URL.RawQuery == "" {
			for _, admission := range h.admissions(r.URL.Path) {
				if admission == nil {
					continue
				}
				if err := admission(); err != nil {
					writeUnavailable(w, err.Error())
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// admissions are the write guards a POST to path must pass: the sign-in file's for routes that write
// only sign-ins, both for a join claim (it commits an account, then a seat), the league file's for
// everything else.
func (h Hosted) admissions(path string) []func() error {
	switch {
	case path == AccountPreferencePath:
		return []func() error{h.SignInAdmission}
	case path == JoinClaimPath:
		return []func() error{h.SignInAdmission, h.WriteAdmission}
	case path == AppSessionPath || strings.HasPrefix(path, "/v1/auth/") || path == PasswordPagePath || path == JoinPagePath:
		return []func() error{h.SignInAdmission}
	}
	return []func() error{h.WriteAdmission}
}

func (h Hosted) writeFailure(w http.ResponseWriter, _ *http.Request, message string, status int) {
	h.failure(w, h.WriteAdmission, message, status)
}

func (h Hosted) failure(w http.ResponseWriter, admission func() error, message string, status int) {
	if admission != nil {
		if err := admission(); err != nil {
			writeUnavailable(w, err.Error())
			return
		}
	}
	if status == http.StatusServiceUnavailable {
		writeUnavailable(w, message)
		return
	}
	http.Error(w, message, status)
}

// sessionRefused reports whether an authentication error is a real refusal (unknown, expired
// or revoked credentials) rather than the store being busy or the request running out of time.
func sessionRefused(err error) bool {
	return errors.Is(err, accounts.ErrSessionRefused) || errors.Is(err, accounts.ErrTokenRefused)
}

// sessionFailure answers an authentication error: a refusal is 401, anything else (store busy,
// timeout, context deadline) is the server being busy, so a valid owner is not told to sign in.
func (h Hosted) sessionFailure(w http.ResponseWriter, r *http.Request, err error) {
	if sessionRefused(err) {
		h.writeFailure(w, r, "session refused", http.StatusUnauthorized)
		return
	}
	logBusyRefusal(r.Context(), "session-busy")
	h.writeFailure(w, r, BusyMessage, http.StatusServiceUnavailable)
}

// leagueHead reads a league's committed head from the store the resolver names for it.
func (h Hosted) leagueHead(ctx context.Context, league string) (int64, error) {
	if h.Leagues == nil {
		return 0, errors.New("league resolver unavailable")
	}
	store, err := h.Leagues.League(ctx, league)
	if err != nil {
		return 0, fmt.Errorf("find league store: %w", err)
	}
	return store.CommittedHead(ctx, league, commissioner.Stream) //nolint:wrapcheck // the store names its read
}

// PhotoPathPrefix is the web player photo route, /v1/headshot/<mfl id>: under /v1 so the tunnel's
// path allowlist passes it. The cache itself answers the desktop's /headshot/<mfl id>.
const PhotoPathPrefix = "/v1/headshot/"

// PhotoSizedPrefix is the versioned route the web app uses: /v1/headshot/350/<mfl id>.
const PhotoSizedPrefix = PhotoPathPrefix + "350/"

// photo serves a player photo on the app host only. A server without a photo cache answers 404,
// which the card reads as "show the team instead".
func (h Hosted) photo(w http.ResponseWriter, r *http.Request) {
	if h.Photos == nil || !validPublicHost(h.PublicHost) || r.Host != h.PublicHost {
		http.NotFound(w, r)
		return
	}
	if id, sized := strings.CutPrefix(r.URL.Path, PhotoSizedPrefix); sized {
		// The size segment gives sharper photos a new address, so a CDN copy of an older size is
		// never reused. The cache itself answers /headshot/<id>.
		r = r.Clone(r.Context())
		r.URL.Path, r.URL.RawPath = "/headshot/"+id, ""
		h.Photos.ServeHTTP(w, r)
		return
	}
	http.StripPrefix("/v1", h.Photos).ServeHTTP(w, r)
}
