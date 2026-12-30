package model

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"gorm.io/gorm"
)

// The column stores the SHA-256 of the original bytes followed by an ordered
// JSON array of block IDs. Do not canonicalize JSON or collapse repeated IDs.
const LogBlockPrefix = "octopus:blocks:v1:"
const LogBlockOffset = len(LogBlockPrefix) + 64 // zero-based offset of '['
const maxBlock = 256 << 10
const minBlock = 2048

type logBlock struct {
	ID     int64
	Digest string
	Data   string
}

func (logBlock) TableName() string { return "relay_log_blocks" }

func logDigest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// Use JSON boundaries when available. Splitting within a string or a UTF-8
// character is also safe because block payloads are binary.
func splitLog(s string) []string {
	var parts []string
	for len(s) > 0 {
		end := min(len(s), maxBlock)
		if end >= minBlock {
			if i := strings.Index(s[minBlock-2:end], "},"); i >= 0 {
				end = minBlock + i
			}
		}
		parts = append(parts, s[:end])
		s = s[end:]
	}
	return parts
}

func encodeBlock(s string) (string, error) {
	var buf bytes.Buffer
	w := gzipWriters.Get().(*gzip.Writer)
	defer gzipWriters.Put(w)
	w.Reset(&buf)
	defer w.Reset(io.Discard)
	if _, err := io.WriteString(w, s); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	if buf.Len() >= len(s) {
		return "r" + base64.RawStdEncoding.EncodeToString([]byte(s)), nil
	}
	return "z" + base64.RawStdEncoding.EncodeToString(buf.Bytes()), nil
}

// StoreLogBody must run in the transaction that stores the referencing row.
// Fetch hashes in batches to avoid a database round trip per repeated block.
func StoreLogBody(tx *gorm.DB, s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if len(s) > maxPackedText {
		return "", errors.New("log body exceeds block format limit")
	}
	parts := splitLog(s)
	keys := make([]string, len(parts))
	ids := make(map[string]int64, len(parts))
	for i, p := range parts {
		keys[i] = logDigest(p)
	}
	for batch := keys; len(batch) > 0; {
		n := min(500, len(batch))
		var found []logBlock
		if err := tx.Select("id", "digest").Where("digest IN ?", batch[:n]).Find(&found).Error; err != nil {
			return "", err
		}
		for _, b := range found {
			ids[b.Digest] = b.ID
		}
		batch = batch[n:]
	}
	order := make([]int64, len(keys))
	for i, k := range keys {
		if ids[k] == 0 {
			data, err := encodeBlock(parts[i])
			if err != nil {
				return "", err
			}
			block := logBlock{Digest: k, Data: data}
			if err := tx.Create(&block).Error; err != nil {
				return "", err
			}
			ids[k] = block.ID
		}
		order[i] = ids[k]
	}
	list, err := json.Marshal(order)
	if err != nil {
		return "", err
	}
	return LogBlockPrefix + logDigest(s) + string(list), nil
}

var blockReaders = sync.Pool{New: func() any { return new(gzip.Reader) }}
var errBlockData = errors.New("incomplete or corrupt relay log body")

// Blocks use base64 so ':' is an unambiguous group_concat separator.
func JoinLogBlocks(manifest, data string) (string, error) {
	if !strings.HasPrefix(manifest, LogBlockPrefix) || len(manifest) <= LogBlockOffset || data == "" {
		return "", errBlockData
	}
	var out strings.Builder
	for part := range strings.SplitSeq(data, ":") {
		if len(part) < 2 || len(part) > base64.RawStdEncoding.EncodedLen(maxBlock)+1 {
			return "", errBlockData
		}
		b, err := base64.RawStdEncoding.DecodeString(part[1:])
		if err != nil {
			return "", errBlockData
		}
		switch part[0] {
		case 'r':
			out.Write(b)
		case 'z':
			r := blockReaders.Get().(*gzip.Reader)
			if err := r.Reset(bytes.NewReader(b)); err != nil {
				return "", errBlockData
			}
			n, err := io.Copy(&out, io.LimitReader(r, maxBlock+1))
			closeErr := r.Close()
			blockReaders.Put(r)
			if err != nil || closeErr != nil || n > maxBlock {
				return "", errBlockData
			}
		default:
			return "", errBlockData
		}
		if out.Len() > maxPackedText {
			return "", errBlockData
		}
	}
	if logDigest(out.String()) != manifest[len(LogBlockPrefix):LogBlockOffset] {
		return "", errBlockData
	}
	return out.String(), nil
}

// Embed the ordered lookup in the same SQLite statement during search. The
// SQLite pool has one connection, so a scalar function must never query it.
func blockLookup(list string) string {
	return `(SELECT group_concat(piece, ':') FROM (
    SELECT coalesce(b.data,'') AS piece FROM json_each(` + list + `) AS p
    LEFT JOIN relay_log_blocks AS b ON b.id=p.value ORDER BY p.key))`
}

// LogSearchSQL accepts only internal column names.
func LogSearchSQL(column string) string {
	list := fmt.Sprintf("substr(%s,%d)", column, LogBlockOffset+1)
	return "CASE WHEN " + column + " GLOB '" + LogBlockPrefix + "*' THEN oct_log_blocks(" + column + "," + blockLookup(list) + ") ELSE oct_log_text(" + column + ") END"
}

func ReadLogBody(tx *gorm.DB, s string) (string, error) {
	if !strings.HasPrefix(s, LogBlockPrefix) {
		return UnpackLogText(s), nil
	}
	if len(s) <= LogBlockOffset {
		return "", errBlockData
	}
	var payload string
	if err := tx.Session(&gorm.Session{NewDB: true}).Raw("SELECT "+blockLookup("?"), s[LogBlockOffset:]).Row().Scan(&payload); err != nil {
		return "", err
	}
	return JoinLogBlocks(s, payload)
}
