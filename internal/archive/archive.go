// Package archive records every HTTP response the app receives, exactly as received, before any
// parser sees it. Transport wraps an http.RoundTripper. As the caller reads a response body, its
// bytes are hashed and gzipped; once the body is read to the end, the Sink stores them. A body
// the caller abandons is logged without its bytes, and a request that fails is logged with its
// error, so the archive shows outages as well as data.
package archive

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	saveDownloadMessage = "The app could not save a downloaded file. Check free disk space and folder permissions, then try again."
	damagedBodyMessage  = "A saved file is damaged or too large to open. Read the data again to replace it."
)

// Fetch is one request's record. SHA256, Size and Gzip are set only when the whole body was
// read.
type Fetch struct {
	URL       string // as first requested, before redirects, with secret query values removed
	Source    string // the registered source, when an importer names it; empty for a live fetch
	Status    int    // 0 when no response arrived
	SHA256    string // of the body as received
	Size      int64
	Gzip      []byte
	Err       string
	FetchedAt time.Time
}

// Sink stores fetch records.
type Sink interface {
	Record(ctx context.Context, f Fetch) error
}

// Transport is an http.RoundTripper that records every request to Sink. A record that cannot be
// stored fails the read, so the archive never silently stops.
type Transport struct {
	Base http.RoundTripper // nil means http.DefaultTransport
	Sink Sink
	// Judge, when set, reads a complete 200 body of at most judgedBytes and returns a refusal reason, or ""
	// for data. A refused fetch is recorded with that reason as its error, body kept, so an API that answers
	// errors with HTTP 200 (MFL) never reads as a good fetch.
	Judge func(url string, body []byte) string
}

// judgedBytes bounds the bodies Judge sees: refusals are short envelopes, never data pages.
const judgedBytes = 4096

// RoundTrip performs the request and wraps the response body in the recorder.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	f := Fetch{URL: originURL(req), FetchedAt: time.Now()}
	ctx := context.WithoutCancel(req.Context())
	resp, err := base.RoundTrip(req)
	if err != nil {
		f.Err = redactSecret(err.Error(), req.URL.Query().Get("APIKEY"))
		if rerr := t.Sink.Record(ctx, f); rerr != nil {
			recordErr := WithMessage(fmt.Errorf("archive: record %s: %w", f.URL, rerr), saveDownloadMessage)
			return nil, &ownerError{cause: errors.Join(err, recordErr), message: recordErr.Error()}
		}
		return nil, err //nolint:wrapcheck // a transport returns its base transport's error as is
	}
	f.Status = resp.StatusCode
	gz, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed) // only an invalid level errors
	rec := &recorder{body: resp.Body, sink: t.Sink, ctx: ctx, fetch: f, hash: sha256.New(), gz: gz}
	if resp.StatusCode == http.StatusOK {
		rec.judge = t.Judge
	}
	rec.secret = req.URL.Query().Get("APIKEY")
	if rec.secret != "" {
		rec.secretBytes = []byte(rec.secret)
		rec.escapedBytes = []byte(url.QueryEscape(rec.secret)) // never shorter than the key itself
	}
	gz.Reset(&rec.buf)
	resp.Body = rec
	return resp, nil
}

// recorder tees a response body into a hash and a gzip buffer, and records once: at the end
// of the body, or at Close if the caller stopped early.
type recorder struct {
	body         io.ReadCloser
	sink         Sink
	ctx          context.Context //nolint:containedctx // the record outlives the request's own context
	fetch        Fetch
	hash         hash.Hash
	buf          bytes.Buffer
	gz           *gzip.Writer
	size         int64
	done         bool
	secret       string
	secretBytes  []byte
	escapedBytes []byte
	tail         []byte
	leaked       bool
	judge        func(url string, body []byte) string
	head         []byte // the body's first judgedBytes+1 bytes, kept only for judge
}

func (r *recorder) Read(p []byte) (int, error) {
	n, err := r.body.Read(p)
	if n > 0 && !r.done {
		if r.secret != "" && !r.leaked {
			r.tail = append(r.tail, p[:n]...)
			r.leaked = bytes.Contains(r.tail, r.secretBytes) || bytes.Contains(r.tail, r.escapedBytes)
			keep := len(r.escapedBytes) - 1
			if len(r.tail) > keep {
				copy(r.tail, r.tail[len(r.tail)-keep:])
				r.tail = r.tail[:keep]
			}
		}
		if r.judge != nil && len(r.head) <= judgedBytes {
			r.head = append(r.head, p[:min(n, judgedBytes+1-len(r.head))]...)
		}
		r.size += int64(n)
		r.hash.Write(p[:n])
		if _, gerr := r.gz.Write(p[:n]); gerr != nil {
			return n, WithMessage(fmt.Errorf("archive: compress %s: %w", r.fetch.URL, gerr), saveDownloadMessage)
		}
	}
	if errors.Is(err, io.EOF) && !r.done {
		if ferr := r.finish(true); ferr != nil {
			return n, ferr
		}
	}
	return n, err //nolint:wrapcheck // io.EOF must reach the caller unwrapped
}

func (r *recorder) Close() error {
	var ferr error
	if !r.done {
		ferr = r.finish(false)
	}
	return errors.Join(r.body.Close(), ferr)
}

// finish records the fetch, with its body when the body was read to the end.
func (r *recorder) finish(complete bool) error {
	r.done = true
	f := r.fetch
	switch {
	case r.leaked:
		log.Printf("the war room: body omitted: credential echoed in response")
		f.Err = "The download included private login information, so its contents were not saved. Try reading the data again."
	case complete:
		if err := r.gz.Close(); err != nil {
			return WithMessage(fmt.Errorf("archive: compress %s: %w", f.URL, err), saveDownloadMessage)
		}
		f.SHA256, f.Size, f.Gzip = hex.EncodeToString(r.hash.Sum(nil)), r.size, r.buf.Bytes()
		if r.judge != nil && len(r.head) <= judgedBytes {
			f.Err = redactSecret(r.judge(f.URL, r.head), r.secret)
		}
	default:
		log.Printf("the war room: body not read to the end")
		f.Err = "The download stopped before it finished. Read the data again."
	}
	if err := r.sink.Record(r.ctx, f); err != nil {
		return WithMessage(fmt.Errorf("archive: record %s: %w", f.URL, err), saveDownloadMessage)
	}
	return nil
}

// originURL is the URL the caller asked for: during a redirect, req is the follow-up request and
// req.Response points back to the hop that caused it. Query values that look like credentials are
// removed, so the archive never holds a secret.
func originURL(req *http.Request) string {
	for req.Response != nil && req.Response.Request != nil {
		req = req.Response.Request
	}
	u := *req.URL
	q := u.Query()
	for k := range q {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "key") || strings.Contains(lk, "token") || strings.Contains(lk, "secret") ||
			strings.Contains(lk, "password") {
			q.Set(k, "REDACTED")
		}
	}
	u.RawQuery = q.Encode()
	u.User = nil
	return u.String()
}

// Largest real body is ~98 MB; the cap only stops a forged size.
const maxArchivedBody = 256 << 20

// ErrBodySize means an archived body's recorded or uncompressed size is invalid.
var ErrBodySize = errors.New("archive: invalid body size")

// Gunzip returns an archived body only when it matches its recorded size.
func Gunzip(body []byte, size int64) ([]byte, error) {
	if size < 0 || size > maxArchivedBody {
		return nil, WithMessage(fmt.Errorf("%w: recorded %d", ErrBodySize, size), damagedBodyMessage)
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, WithMessage(fmt.Errorf("archive: open body: %w", err), damagedBodyMessage)
	}
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(io.LimitReader(zr, size+1))
	if err != nil {
		return nil, WithMessage(fmt.Errorf("archive: read body: %w", err), damagedBodyMessage)
	}
	if int64(len(out)) != size {
		return nil, WithMessage(fmt.Errorf("%w: recorded %d, got %d", ErrBodySize, size, len(out)), damagedBodyMessage)
	}
	return out, nil
}

func redactSecret(message, secret string) string {
	if secret == "" {
		return message
	}
	message = strings.ReplaceAll(message, secret, "[redacted]")
	return strings.ReplaceAll(message, url.QueryEscape(secret), "[redacted]")
}

// WithMessage keeps the cause available to diagnostics without showing it to an owner.
func WithMessage(cause error, message string) error {
	var existing *ownerError
	if errors.As(cause, &existing) {
		message = existing.message
	}
	log.Printf("the war room: %v", cause)
	return &ownerError{cause: cause, message: message}
}

type ownerError struct {
	cause   error
	message string
}

func (e *ownerError) Error() string { return e.message }
func (e *ownerError) Unwrap() error { return e.cause }
