package http

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestReadBodyDecodesGzipAndEnforcesMaxBytes(t *testing.T) {
	payload := []byte(`{"status":"ok"}`)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Encoding": []string{"GZIP"}},
		Body:       io.NopCloser(bytes.NewReader(gzipBytes(t, payload))),
	}

	got, err := ReadBody(resp, WithMaxBodyBytes(int64(len(payload))))
	if err != nil {
		t.Fatalf("ReadBody error: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("got %q, want %q", got, payload)
	}

	oversized := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Encoding": []string{"gzip"}},
		Body:       io.NopCloser(bytes.NewReader(gzipBytes(t, payload))),
	}
	if _, err := ReadBody(oversized, WithMaxBodyBytes(int64(len(payload)-1))); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("err = %v, want ErrBodyTooLarge", err)
	}
}

func TestDecompressMiddlewareDecodesTransparentlyAndSetsHeader(t *testing.T) {
	want := []byte("hello compressed world")
	var seenAcceptEncoding string

	base := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		seenAcceptEncoding = req.Header.Get("Accept-Encoding")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Encoding": []string{"gzip"}},
			Body:       io.NopCloser(bytes.NewReader(gzipBytes(t, want))),
		}, nil
	})

	rt := Chain(base, NewDecompressMiddleware(WithMaxBodyBytes(1024)))
	req, _ := http.NewRequest(http.MethodGet, "https://example.test/", nil)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip error: %v", err)
	}
	defer resp.Body.Close()

	if seenAcceptEncoding != "gzip" {
		t.Fatalf("Accept-Encoding = %q, want gzip", seenAcceptEncoding)
	}
	if resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("Content-Encoding should be stripped after decompression")
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll error: %v", err)
	}
	if string(body) != string(want) {
		t.Fatalf("body = %q, want %q", body, want)
	}

	// Exceeding MaxBodyBytes on plain response returns ErrBodyTooLarge.
	rtSmall := Chain(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("too-long")),
		}, nil
	}), NewDecompressMiddleware(WithMaxBodyBytes(3)))
	req2, _ := http.NewRequest(http.MethodGet, "https://example.test/small", nil)
	if _, err := rtSmall.RoundTrip(req2); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("err = %v, want ErrBodyTooLarge", err)
	}
}

func TestReadBodyReadsViperMaxBytesAndAllowsOptionOverride(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	viper.Set("gosdk.body.max_bytes", 4)
	resp1 := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("12345")),
	}
	if _, err := ReadBody(resp1); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("err = %v, want ErrBodyTooLarge from viper max_bytes", err)
	}

	resp2 := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("12345")),
	}
	got, err := ReadBody(resp2, WithMaxBodyBytes(10))
	if err != nil || string(got) != "12345" {
		t.Fatalf("explicit option override failed: got=%q err=%v", got, err)
	}
}
