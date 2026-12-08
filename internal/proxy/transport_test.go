package proxy

import (
	"testing"
	"time"
)

func TestNewUpstreamTransport(t *testing.T) {
	tr := newUpstreamTransport(5 * time.Second)

	if tr.Proxy == nil {
		t.Fatal("Proxy is nil; expected ProxyFromEnvironment")
	}
	if tr.ResponseHeaderTimeout != 5*time.Second {
		t.Fatalf("ResponseHeaderTimeout = %s", tr.ResponseHeaderTimeout)
	}
	if tr.MaxResponseHeaderBytes != 1<<20 {
		t.Fatalf("MaxResponseHeaderBytes = %d", tr.MaxResponseHeaderBytes)
	}
	if !tr.DisableCompression {
		t.Fatal("DisableCompression = false")
	}
	if !tr.ForceAttemptHTTP2 {
		t.Fatal("ForceAttemptHTTP2 = false")
	}
	if tr.MaxIdleConns != 100 || tr.MaxIdleConnsPerHost != 100 {
		t.Fatalf("idle conns = %d/%d", tr.MaxIdleConns, tr.MaxIdleConnsPerHost)
	}
	if tr.IdleConnTimeout != 90*time.Second {
		t.Fatalf("IdleConnTimeout = %s", tr.IdleConnTimeout)
	}
	if tr.TLSHandshakeTimeout != 10*time.Second {
		t.Fatalf("TLSHandshakeTimeout = %s", tr.TLSHandshakeTimeout)
	}
	if tr.ExpectContinueTimeout != 1*time.Second {
		t.Fatalf("ExpectContinueTimeout = %s", tr.ExpectContinueTimeout)
	}
	if tr.TLSClientConfig != nil {
		t.Fatalf("TLSClientConfig = %+v, want nil", tr.TLSClientConfig)
	}
}
