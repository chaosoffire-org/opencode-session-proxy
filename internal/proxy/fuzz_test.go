package proxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Fuzz input bounds.
//
// The engine can grow the body and mutate the int64 limit to enormous values;
// minimizing those inputs is expensive and rarely useful for this buffer.
// 64 KiB bodies and a 1 MiB limit keep every execution cheap while still
// exercising the below-limit, exact-limit, and above-limit buffer paths. The
// production 1 GiB configuration cap is covered by config tests, and the
// MaxInt64 limit+1 overflow guard by TestBufferRequestBodyLimitOverflowGuard.
//
// The CI smoke also passes -fuzzminimizetime=0. Bounding inputs alone did not
// stop the apparent stall: after a new coverage edge the engine spends the rest
// of the fixed 10-second run minimizing that input (default 60s per attempt),
// which shows up as 0 execs/sec. Disabling minimization keeps the smoke
// exploring; developers can omit the flag when they want minimization.
const (
	fuzzMaxBody  = 64 << 10 // 64 KiB
	fuzzMaxLimit = 1 << 20  // 1 MiB
)

func FuzzBufferBody(f *testing.F) {
	f.Add([]byte(nil), int64(0))
	f.Add([]byte(""), int64(10))
	f.Add([]byte("hello"), int64(10))
	f.Add([]byte(`{"messages":[]}`), int64(4))
	f.Add([]byte(strings.Repeat("x", 100)), int64(10))
	f.Add([]byte("hello"), int64(-1))
	f.Add([]byte("hello"), int64(fuzzMaxLimit))
	f.Add([]byte(strings.Repeat("x", 100)), int64(fuzzMaxBody))

	f.Fuzz(func(t *testing.T, data []byte, limit int64) {
		if len(data) > fuzzMaxBody {
			t.Skipf("body is %d bytes; fuzz budget is %d", len(data), fuzzMaxBody)
		}
		if limit < 0 {
			limit = 0
		}
		if limit > fuzzMaxLimit {
			limit = fuzzMaxLimit
		}
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(data))
		body, ok := bufferRequestBody(req, limit)

		if ok && !bytes.Equal(body, data) {
			t.Fatalf("buffered body = %q, want %q", body, data)
		}
		if ok && req.ContentLength != int64(len(data)) {
			t.Fatalf("ContentLength = %d, want %d", req.ContentLength, len(data))
		}

		got, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("forwarded body = %q, want %q", got, data)
		}
		if err := req.Body.Close(); err != nil {
			t.Fatalf("close body: %v", err)
		}
	})
}
