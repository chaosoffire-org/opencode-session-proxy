package proxy

import (
	"bytes"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
)

// bufferRequestBody reads at most limit bytes so the session hash can inspect
// the body, then replaces it with a re-readable copy for the upstream request.
//
// ok=false means the body was not buffered and must not be hashed. The body is
// left untouched, or restored with a wrapper that replays what was read and
// closes the original exactly once.
func bufferRequestBody(r *http.Request, limit int64) (body []byte, ok bool) {
	if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
		return nil, false
	}
	if encoding := r.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, false
	}
	if r.ContentLength > limit {
		return nil, false
	}

	readLimit := limit
	if limit < math.MaxInt64 {
		readLimit = limit + 1
	}

	original := r.Body
	body, err := io.ReadAll(io.LimitReader(original, readLimit))
	if err != nil {
		r.Body = newRestoredBody(body, original)
		return nil, false
	}
	if int64(len(body)) > limit {
		r.Body = newRestoredBody(body, original)
		return nil, false
	}

	_ = original.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	return body, true
}

// restoredBody replays the bytes already read, then continues from the
// original body. Closing it closes the original body exactly once.
type restoredBody struct {
	reader   io.Reader
	original io.ReadCloser
	once     sync.Once
	closeErr error
}

func newRestoredBody(prefix []byte, original io.ReadCloser) io.ReadCloser {
	return &restoredBody{
		reader:   io.MultiReader(bytes.NewReader(prefix), original),
		original: original,
	}
}

func (b *restoredBody) Read(p []byte) (int, error) {
	return b.reader.Read(p)
}

func (b *restoredBody) Close() error {
	b.once.Do(func() {
		b.closeErr = b.original.Close()
	})
	return b.closeErr
}
