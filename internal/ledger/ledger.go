// Package ledger stores records in a file that only grows. Each line carries
// the hash of the previous one, so changing an old line breaks the chain.
package ledger

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"
)

// Record is one line of the ledger.
type Record struct {
	At      time.Time       `json:"at"`
	Kind    string          `json:"kind"`
	Feature string          `json:"feature,omitempty"`
	Flow    string          `json:"flow,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	Prev    string          `json:"prev"`
	Hash    string          `json:"hash"`
}

// Decode reads the record's data into v.
func (r Record) Decode(v any) error {
	if err := json.Unmarshal(r.Data, v); err != nil {
		return fmt.Errorf("record %s of %s: %w", r.Kind, r.At.Format(time.RFC3339), err)
	}
	return nil
}

func (r Record) sum() string {
	r.Hash = ""
	b, _ := json.Marshal(r) // a Record read from JSON or built by Append always encodes
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// BrokenError says which line no longer matches the chain.
type BrokenError struct{ Line int }

func (e BrokenError) Error() string { return fmt.Sprintf("ledger changed at line %d", e.Line) }

// Ledger is an append-only file.
type Ledger struct{ Path string }

// Read returns every record, or a BrokenError if any line was changed,
// removed from the middle or left incomplete.
func (l Ledger) Read() ([]Record, error) {
	b, err := os.ReadFile(l.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parse(b)
}

func parse(b []byte) ([]Record, error) {
	var out []Record
	prev := ""
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 64<<20)
	for n := 1; sc.Scan(); n++ {
		var r Record
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.Prev != prev || r.sum() != r.Hash {
			return nil, BrokenError{n}
		}
		prev = r.Hash
		out = append(out, r)
	}
	return out, sc.Err()
}

// Append adds one record. It checks the whole chain first, under a lock, so
// two processes never write at the same time.
func (l Ledger) Append(kind, feature, flow string, data any) (Record, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return Record{}, err
	}
	f, err := os.OpenFile(l.Path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return Record{}, err
	}
	defer f.Close() //nolint:errcheck // the write below is synced and checked
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return Record{}, err
	}
	old, err := l.Read()
	if err != nil {
		return Record{}, err
	}
	r := Record{At: time.Now().UTC(), Kind: kind, Feature: feature, Flow: flow, Data: raw}
	if len(old) > 0 {
		r.Prev = old[len(old)-1].Hash
	}
	r.Hash = r.sum()
	line, err := json.Marshal(r)
	if err != nil {
		return Record{}, err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return Record{}, err
	}
	return r, f.Sync()
}
