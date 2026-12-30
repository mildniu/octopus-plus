package model

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"strings"
	"sync"

	"gorm.io/gorm"
)

const packedLogPrefix = "octopus:gzip:v1:"
const maxPackedText = 64 << 20

var gzipWriters = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed); return w }}

// PackLogText encodes the legacy storage format for downgrades. Escape
// reserved prefixes even when the original client payload is short.
func PackLogText(s string) string {
	reserved := strings.HasPrefix(s, LogBlockPrefix) || strings.HasPrefix(s, packedLogPrefix)
	if (!reserved && len(s) < 8192) || len(s) > maxPackedText {
		return s
	}
	var buf bytes.Buffer
	w := gzipWriters.Get().(*gzip.Writer)
	w.Reset(&buf)
	_, err := io.WriteString(w, s)
	closeErr := w.Close()
	w.Reset(io.Discard)
	gzipWriters.Put(w)
	if err != nil || closeErr != nil || (!reserved && base64.StdEncoding.EncodedLen(buf.Len())+len(packedLogPrefix) > len(s)*9/10) {
		return s
	}
	return packedLogPrefix + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func UnpackLogText(s string) string {
	data, ok := strings.CutPrefix(s, packedLogPrefix)
	if !ok || len(data) > maxPackedText {
		return s
	}
	r, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
	if err != nil {
		return s
	}
	defer r.Close()
	var out strings.Builder
	n, err := io.Copy(&out, io.LimitReader(r, maxPackedText+1))
	if err != nil || n > maxPackedText {
		return s
	}
	return out.String()
}

func (row *RelayLog) AfterFind(tx *gorm.DB) error {
	if tx.Dialector.Name() == "sqlite" {
		var err error
		row.RequestContent, err = ReadLogBody(tx, row.RequestContent)
		if err != nil {
			return err
		}
		row.ResponseContent, err = ReadLogBody(tx, row.ResponseContent)
		return err
	}
	return nil
}
