package ingestion

import (
	"compress/gzip"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Shared plumbing for external static files (nflverse, DynastyProcess). CSV columns bind by name,
// bodies are byte-capped, and failures are loud.

// NACell is how R-generated CSVs write a missing value.
const NACell = "NA"

// DefaultMaxCSVBytes caps a CSV read; a fetcher reading a larger file raises it deliberately.
const DefaultMaxCSVBytes = 64 << 20

// IsMissing reports an empty or "NA" cell.
func IsMissing(s string) bool { return s == "" || s == NACell }

// openCappedCSV GETs a CSV, checks the status and returns a reader capped at maxBytes, the
// LimitedReader for the over-cap check, and a cleanup func. When gz, the cap applies to the
// decompressed bytes, which also bounds a gzip bomb; a non-gzip body fails on its header.
func openCappedCSV(ctx context.Context, client *http.Client, url string, maxBytes int64, gz bool,
) (*csv.Reader, *io.LimitedReader, func(), error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("ingestion: build CSV request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("ingestion: fetch CSV %s: %w", url, err)
	}
	cleanup := func() { _ = resp.Body.Close() }

	if resp.StatusCode != http.StatusOK {
		cleanup()
		return nil, nil, nil, fmt.Errorf("ingestion: CSV %s unexpected status %d", url, resp.StatusCode)
	}

	var src io.Reader = resp.Body
	if gz {
		zr, gzErr := gzip.NewReader(resp.Body)
		if gzErr != nil {
			cleanup()
			return nil, nil, nil, fmt.Errorf("ingestion: gunzip CSV %s: %w", url, gzErr)
		}
		base := cleanup
		cleanup = func() { _ = zr.Close(); base() }
		src = zr
	}

	// Read one byte past the cap; consuming it means the file was over budget.
	lr := &io.LimitedReader{R: src, N: maxBytes + 1}
	return csv.NewReader(lr), lr, cleanup, nil
}

// ScanCSV streams an external CSV one data row at a time, passing the header row and each data
// row to onRow. It fails on an empty body, a ragged row, a non-200 status, or a body over
// maxBytes rather than silently dropping a tail of players. Returning an error from onRow stops
// the scan and returns that error.
func ScanCSV(ctx context.Context, client *http.Client, url string, maxBytes int64,
	onRow func(header, row []string) error,
) error {
	return ScanCSVWithHeader(ctx, client, url, maxBytes, nil, onRow)
}

// ScanCSVWithHeader behaves like ScanCSV and, when checkHeader is non-nil, calls it once on the
// header row before reading any data rows so a header-only CSV with bad columns still fails.
func ScanCSVWithHeader(ctx context.Context, client *http.Client, url string, maxBytes int64,
	checkHeader func(header []string) error,
	onRow func(header, row []string) error,
) error {
	r, lr, cleanup, err := openCappedCSV(ctx, client, url, maxBytes, false)
	if err != nil {
		return err
	}
	defer cleanup()

	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("ingestion: CSV %s returned no rows (not even a header)", url)
	}
	if err != nil {
		return fmt.Errorf("ingestion: read CSV %s: %w", url, err)
	}
	if lr.N == 0 {
		return fmt.Errorf("ingestion: CSV %s exceeds %d-byte cap", url, maxBytes)
	}
	if checkHeader != nil {
		if err := checkHeader(header); err != nil {
			return err
		}
	}

	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			if lr.N == 0 {
				return fmt.Errorf("ingestion: CSV %s exceeds %d-byte cap", url, maxBytes)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("ingestion: read CSV %s: %w", url, err)
		}
		if lr.N == 0 {
			return fmt.Errorf("ingestion: CSV %s exceeds %d-byte cap", url, maxBytes)
		}
		if err := onRow(header, rec); err != nil {
			return err
		}
	}
}

// CSVColumns maps each required column name to its header index, stripping a leading UTF-8
// BOM. New or reordered columns are fine; a missing required one is an error.
func CSVColumns(header []string, names ...string) (map[string]int, error) {
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], "\ufeff")
	}

	pos := make(map[string]int, len(names))
	for _, name := range names {
		idx := -1
		for i, h := range header {
			if strings.TrimSpace(h) == name {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, fmt.Errorf("ingestion: CSV missing required column %q", name)
		}
		pos[name] = idx
	}
	return pos, nil
}

// Get fetches url and returns its body, failing on a status other than 200 and on a body over
// maxBytes rather than reading a truncated file.
func Get(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("ingestion: request %s: %w", url, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ingestion: fetch %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ingestion: %s answered %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("ingestion: read %s: %w", url, err)
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("ingestion: %s is over %d bytes", url, maxBytes)
	}
	return body, nil
}
