package serverhttp_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/accounts"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
	"github.com/secureprospective/TheWarRoom/internal/measures"
	"github.com/secureprospective/TheWarRoom/internal/mflmirror"
	"github.com/secureprospective/TheWarRoom/internal/serverhttp"
	accountstore "github.com/secureprospective/TheWarRoom/internal/store/accounts"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
	"github.com/secureprospective/TheWarRoom/internal/store/personal"
	"github.com/secureprospective/TheWarRoom/tools/hostedfixture"
)

type e2eReadyPayload struct {
	URL          string             `json:"url"`
	Host         string             `json:"host"`
	CA           string             `json:"ca"`
	League       string             `json:"league"`
	Commissioner e2eCommissionerCfg `json:"commissioner"`
}

type e2eCommissionerCfg struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Code     string `json:"code"`
}

func makeE2ETLS(t *testing.T, host string) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: host},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{host},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return pair, string(certPEM)
}

func TestE2EHarnessServer(t *testing.T) {
	if os.Getenv("TWR_E2E_HARNESS") != "1" {
		t.Skip("set TWR_E2E_HARNESS=1 to run the frontend E2E server harness")
	}
	const (
		host     = "league.example"
		league   = "native.hosted"
		username = "commissioner"
		password = "private-password"
	)
	registry, err := measures.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	store, pools := fixtureStore(t, filepath.Join(t.TempDir(), "server.db"), registry)
	initializePrivateEntriesFixture(t, pools)

	credentials := accountstore.New(pools)
	passwords := accounts.New(credentials)
	creds := accounts.RawCredentials{Username: username, Password: password}
	principal, err := hostedfixture.Bootstrap(t.Context(), credentials, creds)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := hostedfixture.CreateWorkflowLeague(t.Context(), store, principal)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := governance.Apply(governance.State{}, governance.LeagueCreated{
		Creator:    principal,
		Franchises: []governance.FranchiseID{"franchise.01", "franchise.02"},
	})
	if err != nil {
		t.Fatal(err)
	}
	totp, err := accounts.NewTOTP(passwords, credentials, bytes.Repeat([]byte{19}, 32))
	if err != nil {
		t.Fatal(err)
	}
	// Advance store clock past CreateWorkflowLeague's 2s DraftStart offset so pick #1 is open immediately.
	skew := &atomic.Int64{}
	skew.Store(int64(10 * time.Second))
	store.SetClock(func() time.Time { return time.Now().Add(time.Duration(skew.Load())) })

	// Confirm TOTP in the previous 30s window so the current window's code is accepted for login StepUp.
	acctNow := &atomic.Int64{}
	now := time.Now().UTC()
	acctNow.Store(now.Add(-30 * time.Second).UnixNano())
	credentials.SetClock(func() time.Time { return time.Unix(0, acctNow.Load()).UTC() })
	setup, err := totp.Begin(t.Context(), creds)
	if err != nil {
		t.Fatal(err)
	}
	confirmCode, err := hostedfixture.Code(setup.Seed, time.Unix(0, acctNow.Load()).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := totp.Confirm(t.Context(), creds, accounts.RawTOTP{Code: confirmCode}); err != nil {
		t.Fatal(err)
	}
	acctNow.Store(now.UnixNano())
	loginCode, err := hostedfixture.Code(setup.Seed, now)
	if err != nil {
		t.Fatal(err)
	}

	football, err := store.LoadFootball(t.Context(), digest)
	if err != nil {
		t.Fatal(err)
	}
	store.SetPinnedFootball(football)
	confirmations, err := serverhttp.NewConfirmations()
	if err != nil {
		t.Fatal(err)
	}
	entries := personal.NewLeague(pools)
	mirror := mflmirror.NewStore(pools, func() time.Time { return time.Now().Add(time.Duration(skew.Load())) })
	pin := serverhttp.LeaguePin{Store: store, Personal: entries, Mirror: mirror, Football: football, Digest: digest}
	handler := serverhttp.Hosted{
		Publisher:          serverhttp.NewPublisher(),
		LiveGames:          leagueservice.NewLiveGames(),
		Tokens:             accounts.NewTokens(credentials, serverhttp.TokenPolicy{Store: store}),
		Confirmations:      confirmations,
		Store:              store,
		Leagues:            history.NewOneFile(store),
		Sessions:           accounts.NewSessions(passwords, credentials),
		AccountPreferences: credentials,
		TOTP:               totp,
		Enrollment:         accounts.NewEnrollment(credentials, enrollmentAuthority{policy: policy, principal: principal}),
		Passwords:          passwords,
		Worker:             leagueservice.NewDueWorker(history.NewOneFile(store), football.PlayerFacts, workflowClock{skew}),
		Recovery:           accounts.NewRecovery(passwords, credentials, [32]byte{}),
		Join:               accounts.NewJoin(credentials, leagueservice.JoinSeats{Store: store}, nil),
		Registry:           "id,name,gm_question,governs\nCM-053,Note,What changed?,\nCM-018,Franchise,What is this franchise called?,\n",
		PublicHost:         host,
		FootballDigest:     digest,
		Football:           football,
		Pins:               func(context.Context, string) serverhttp.LeaguePin { return pin },
		Replies:            serverhttp.NewReplyCache(64 << 20),
		Requests:           serverhttp.NewRequestTally(),
	}

	cert, caPEM := makeE2ETLS(t, host)
	server := httptest.NewUnstartedServer(handler.Handler())
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	t.Cleanup(server.Close)

	payload, err := json.Marshal(e2eReadyPayload{
		URL:    server.URL,
		Host:   host,
		CA:     caPEM,
		League: league,
		Commissioner: e2eCommissionerCfg{
			Username: username,
			Password: password,
			Code:     loginCode,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(os.Stdout, "E2E_READY %s\n", payload); err != nil {
		t.Fatal(err)
	}
	_ = os.Stdout.Sync()

	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(done)
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sig)
	select {
	case <-done:
	case <-sig:
	}
}
