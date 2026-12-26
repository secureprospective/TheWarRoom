package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
	accountstore "github.com/secureprospective/TheWarRoom/internal/store/accounts"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
	"github.com/secureprospective/TheWarRoom/internal/store/personal"
)

// Every league on a hosted server has its own file, leagues/<league>/league.db beside server.db, with
// its own writer, audit chain, off-site backup set and write guard (Christopher, 2026-11-14: "Each league
// needs its own dedicated, segregated database that doesn't mix from one league to the next league").
// Each is opened with the shared football reference file attached read-only. server.db itself keeps
// only the record that its leagues were split out (leagueSplit).
const (
	leaguesFolder  = "leagues"
	leagueFileName = "league.db"
	// leagueReaders caps each league file's readers: a server holds many small files, not one big one.
	leagueReaders = 4
)

var errNoLeague = errors.New("league access unavailable")

// validLeagueID is the league ids a file may be named for: the hosted request check's shape, limited to
// characters that are safe as one folder name.
func validLeagueID(id string) bool {
	if !strings.HasPrefix(id, "native.") || len(id) <= len("native.") || len(id) > 128 {
		return false
	}
	return !strings.ContainsFunc(id, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '.' && r != '_' && r != '-'
	})
}

func leaguesRoot(serverPath string) string {
	return filepath.Join(filepath.Dir(serverPath), leaguesFolder)
}

func leagueFilePath(root, league string) (string, error) {
	if !validLeagueID(league) {
		return "", fmt.Errorf("%q cannot be a league on this server", league)
	}
	return filepath.Join(root, league, leagueFileName), nil
}

// leagueFiles is the server's open league files. All are opened at start and stay open: a server holds
// a few dozen leagues at most, each capped at leagueReaders readers.
type leagueFiles struct {
	root      string
	reference *db.Pools
	// family gives every league's store the same registry, clock and commit signal.
	family *history.Store
	// shared is the closed shared chain's head, named in every league file created here.
	shared db.AuditHead
	mu     sync.RWMutex
	open   map[string]*leagueFile
	// added runs for a league created while the server runs (its backup manager and write guard).
	added func(league string, pools *db.Pools)
}

type leagueFile struct {
	pools *db.Pools
	store *history.Store
	// moving is set while the league is on its way to another server (league_move.go): it reads, but
	// does not change.
	moving bool
}

type leagueTarget struct{ name, path string }

// openLeagueFiles opens every league file under root. A folder that is not a valid league, or a file
// that names another league, stops the start: nothing is guessed.
func openLeagueFiles(ctx context.Context, root string, reference *db.Pools, family *history.Store, shared db.AuditHead) (*leagueFiles, error) {
	files := &leagueFiles{root: root, reference: reference, family: family, shared: shared, open: map[string]*leagueFile{}}
	targets, err := scanLeagueTargets(root)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return files, nil
	}
	opened, err := files.openTargets(ctx, targets)
	if err != nil {
		return nil, err
	}
	for i, t := range targets {
		files.open[t.name] = opened[i]
	}
	return files, nil
}

func scanLeagueTargets(root string) ([]leagueTarget, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the league files: %w", err)
	}
	var targets []leagueTarget
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path, err := leagueFilePath(root, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("the leagues folder holds %s, which is not a league; nothing was changed", entry.Name())
		}
		if !fileExists(path) {
			continue // an archived or half-made league folder holds no league.db
		}
		targets = append(targets, leagueTarget{name: entry.Name(), path: path})
	}
	return targets, nil
}

func (f *leagueFiles) openTargets(ctx context.Context, targets []leagueTarget) ([]*leagueFile, error) {
	opened := make([]*leagueFile, len(targets))
	openErrs := make([]error, len(targets))
	workers := min(runtime.GOMAXPROCS(0), len(targets))
	jobs := make(chan int, len(targets))
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				opened[i], openErrs[i] = f.openFile(ctx, targets[i].name, targets[i].path, false)
			}
		}()
	}
	wg.Wait()
	if err := errors.Join(openErrs...); err != nil {
		for _, file := range opened {
			if file != nil {
				err = errors.Join(err, file.pools.Close())
			}
		}
		return nil, err
	}
	return opened, nil
}

func (f *leagueFiles) openFile(ctx context.Context, league, path string, create bool) (*leagueFile, error) {
	pools, err := db.OpenWithReference(ctx, path, history.LeagueSchemaVersion(), f.reference)
	if err != nil {
		return nil, fmt.Errorf("open league %s: %w", league, err)
	}
	pools.Read().SetMaxOpenConns(leagueReaders)
	pools.Read().SetMaxIdleConns(leagueReaders)
	if create {
		err = history.CreateLeagueFile(ctx, pools, history.LeagueFile{League: league, Shared: f.shared})
	} else {
		err = history.MigrateLeague(ctx, pools)
	}
	if err == nil {
		err = checkLeagueFile(ctx, pools, league)
	}
	store := f.family.Over(pools)
	if err == nil {
		_, err = store.VerifyAudit(ctx)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("league %s: %w", league, err), pools.Close())
	}
	return &leagueFile{pools: pools, store: store, moving: fileExists(filepath.Join(filepath.Dir(path), movingFile))}, nil
}

func checkLeagueFile(ctx context.Context, pools *db.Pools, league string) error {
	file, err := history.ReadLeagueFile(ctx, pools)
	if err != nil {
		return err //nolint:wrapcheck // the caller names the league
	}
	if file.League != league {
		return fmt.Errorf("its file belongs to league %s; nothing was changed", file.League)
	}
	return nil
}

// create makes a new league's file. The league must not be on this server yet.
func (f *leagueFiles) create(ctx context.Context, league string) (*history.Store, error) {
	path, err := leagueFilePath(f.root, league)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.open[league] != nil || fileExists(path) {
		return nil, fmt.Errorf("league %s is already on this server", league)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("make league %s's folder: %w", league, err)
	}
	file, err := f.openFile(ctx, league, path, true)
	if err != nil {
		return nil, errors.Join(err, removeDatabase(path))
	}
	if err := syncPath(filepath.Dir(path)); err != nil {
		return nil, errors.Join(err, file.pools.Close())
	}
	f.open[league] = file
	if f.added != nil {
		f.added(league, file.pools)
	}
	return file.store, nil
}

// adopt opens a league file that was put in place under root (a restored league) and serves it.
func (f *leagueFiles) adopt(ctx context.Context, league string) (*history.Store, error) {
	path, err := leagueFilePath(f.root, league)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.open[league] != nil {
		return nil, fmt.Errorf("league %s is already open", league)
	}
	file, err := f.openFile(ctx, league, path, false)
	if err != nil {
		return nil, err
	}
	f.open[league] = file
	if f.added != nil {
		f.added(league, file.pools)
	}
	return file.store, nil
}

// store is league's own store; ok is false for a league this server does not hold.
func (f *leagueFiles) store(league string) (*history.Store, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	file := f.open[league]
	if file == nil {
		return nil, false
	}
	return file.store, true
}

func (f *leagueFiles) pools(league string) (*db.Pools, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	file := f.open[league]
	if file == nil {
		return nil, false
	}
	return file.pools, true
}

// leagues is every league this server holds, in order.
func (f *leagueFiles) leagues() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]string, 0, len(f.open))
	for league := range f.open {
		out = append(out, league)
	}
	slices.Sort(out)
	return out
}

func (f *leagueFiles) stores() []*history.Store {
	var out []*history.Store
	for _, league := range f.leagues() {
		if store, ok := f.store(league); ok {
			out = append(out, store)
		}
	}
	return out
}

// fence reserves the writer of every league affected by a credential-withdrawing sign-in write,
// in league order, before the sign-in transaction commits. If checking governance membership fails
// it fails closed (reserves the league). If a new target league appears while reserving writers,
// it releases, unions and sorts the target set, and retries up to maxFenceRounds.
func (f *leagueFiles) fence(ctx context.Context, scope accountstore.FenceScope) (func(), error) {
	const maxFenceRounds = 4
	held := make(map[string]bool)
	for range maxFenceRounds {
		for _, league := range f.fenceTargets(ctx, scope) {
			held[league] = true
		}
		if len(held) == 0 {
			return func() {}, nil
		}
		ordered := slices.Sorted(maps.Keys(held))
		var conns []interface{ Close() error }
		release := func() {
			for i := len(conns) - 1; i >= 0; i-- {
				_ = conns[i].Close()
			}
		}
		for _, league := range ordered {
			pools, ok := f.pools(league)
			if !ok {
				continue
			}
			conn, err := pools.Write().Conn(ctx)
			if err != nil {
				release()
				return nil, fmt.Errorf("reserve league %s's writer: %w", league, err)
			}
			conns = append(conns, conn)
		}
		after := f.fenceTargets(ctx, scope)
		complete := true
		for _, league := range after {
			if !held[league] {
				held[league] = true
				complete = false
			}
		}
		if complete {
			return release, nil
		}
		release()
	}
	return nil, fmt.Errorf("reserve league writers: targets kept changing during reservation")
}

func (f *leagueFiles) fenceTargets(ctx context.Context, scope accountstore.FenceScope) []string {
	open := f.leagues()
	if scope.All {
		return open
	}
	wanted := make(map[string]bool, len(scope.Leagues))
	for _, league := range scope.Leagues {
		wanted[league] = true
	}
	var targets []string
	for _, league := range open {
		if wanted[league] || (len(scope.Principals) > 0 && f.leagueHoldsAnyPrincipal(ctx, league, scope.Principals)) {
			targets = append(targets, league)
		}
	}
	return targets
}

func (f *leagueFiles) leagueHoldsAnyPrincipal(ctx context.Context, league string, principals []string) bool {
	store, ok := f.store(league)
	if !ok {
		return false
	}
	records, err := store.SharedCommissionerRecords(ctx, league)
	if err != nil {
		return true
	}
	if len(records) == 0 {
		return false
	}
	state, err := commissioner.GovernanceState(records)
	if err != nil {
		return true
	}
	for _, p := range principals {
		if state.HasAuthority(governance.Principal(p)) {
			return true
		}
	}
	return false
}

// remove closes league's file and forgets it (the file itself is moved by the caller).
func (f *leagueFiles) remove(league string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	file := f.open[league]
	if file == nil {
		return fmt.Errorf("league %s is not on this server", league)
	}
	delete(f.open, league)
	return file.pools.Close() //nolint:wrapcheck // db names the file
}

// discard closes and deletes a league file nothing names yet (a load that failed); "" is a no-op.
func (f *leagueFiles) discard(league string) error {
	if league == "" {
		return nil
	}
	path, err := leagueFilePath(f.root, league)
	if err != nil {
		return err
	}
	return errors.Join(f.remove(league), removeDatabase(path), os.Remove(filepath.Dir(path)))
}

func (f *leagueFiles) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var errs []error
	for league, file := range f.open {
		if err := file.pools.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close league %s: %w", league, err))
		}
	}
	f.open = map[string]*leagueFile{}
	return errors.Join(errs...)
}

// draftQueue reads one franchise owner's private draft queue from the league's own file.
func (f *leagueFiles) draftQueue(ctx context.Context, league, franchise string) ([]string, error) {
	pools, ok := f.pools(league)
	if !ok {
		return nil, errNoLeague
	}
	entries, err := personal.NewLeague(pools).ReadFranchise(ctx, franchise)
	if err != nil {
		return nil, fmt.Errorf("read draft queue: %w", err)
	}
	return leagueservice.QueuedPlayers(entries), nil
}
