package researchfeeds

import (
	"bytes"
	"encoding/csv"
	"io"
	"os"
	"reflect"
	"strconv"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func sample(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func readFixtureDepthCSV(t *testing.T, body []byte) []RawDepth {
	t.Helper()
	reader := csv.NewReader(bytes.NewReader(body))
	header, err := reader.Read()
	if err != nil {
		t.Fatal(err)
	}
	indexes := make(map[string]int, len(header))
	for i, h := range header {
		indexes[h] = i
	}
	var rows []RawDepth
	for {
		cells, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		get := func(key string) string { return cells[indexes[key]] }
		group, ge := strconv.ParseInt(get("pos_grp_id"), 10, 32)
		slot, se := strconv.ParseInt(get("pos_slot"), 10, 32)
		rank, re := strconv.ParseInt(get("pos_rank"), 10, 32)
		if ge != nil || se != nil || re != nil {
			t.Fatal("invalid fixture depth CSV numbers")
		}
		espn, gsis := get("espn_id"), get("gsis_id")
		rows = append(rows, RawDepth{
			DT: get("dt"), Team: get("team"), Name: get("player_name"),
			ESPN: &espn, GSIS: &gsis, GroupID: int32(group), Group: get("pos_grp"),
			Position: get("pos_abb"), Slot: int32(slot), Rank: int32(rank),
		})
	}
	return rows
}

func TestRealDepthNewestSnapshotParquet(t *testing.T) {
	rows, err := newestDepth(readFixtureDepthCSV(t, sample(t, "depth_charts_2026_latest.csv")))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2333 || rows[0].Team != "ARI" {
		t.Fatal(len(rows), rows[0])
	}
	var buf bytes.Buffer
	older := rows[0]
	older.DT = "2026-10-10T13:56:31Z"
	older.Name = "Old snapshot"
	if err := parquet.Write(&buf, append(rows, older)); err != nil {
		t.Fatal(err)
	}
	got, err := ParseDepth(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows, got) {
		t.Fatal("parquet newest snapshot differs from fixture rows")
	}
	for _, r := range got {
		if r.Name == "Old snapshot" {
			t.Fatal("old snapshot leaked")
		}
	}
	older.Rank = 0
	buf.Reset()
	if err := parquet.Write(&buf, append(rows, older)); err != nil {
		t.Fatal(err)
	}
	if got, err := ParseDepth(buf.Bytes()); err == nil || got != nil {
		t.Fatalf("invalid discarded history admitted: %d rows, %v", len(got), err)
	}
	// Reject non-parquet bytes in ParseDepth.
	if _, err := ParseDepth([]byte("not-a-parquet-file")); err == nil {
		t.Fatal("malformed parquet accepted")
	}
}
