package http

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spf13/viper"
)

// ErrBodyTooLarge is returned when a decoded response body exceeds MaxBodyBytes.
var ErrBodyTooLarge = errors.New("http: response body exceeds MaxBodyBytes")

type bodyOptions struct {
	maxBodyBytes int64
}

// BodyOption configures ReadBody and NewDecompressMiddleware.
type BodyOption func(*bodyOptions)

// WithMaxBodyBytes caps the size of a single response body after gzip
// decompression. Zero or negative values disable the cap.
func WithMaxBodyBytes(n int64) BodyOption {
	return func(o *bodyOptions) { o.maxBodyBytes = n }
}

func resolveBodyOptions(opts ...BodyOption) bodyOptions {
	var cfg bodyOptions
	if viper.IsSet("gosdk.body.max_bytes") {
		cfg.maxBodyBytes = viper.GetInt64("gosdk.body.max_bytes")
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// ReadBody consumes resp.Body, transparently decoding gzip when
// Content-Encoding advertises it, and enforcing any configured MaxBodyBytes cap.
// Implicit viper override: gosdk.body.max_bytes.
func ReadBody(resp *http.Response, opts ...BodyOption) ([]byte, error) {
	if resp == nil || resp.Body == nil {
		return nil, nil
	}
	defer resp.Body.Close()

	cfg := resolveBodyOptions(opts...)

	var reader io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("http: gzip reader: %w", err)
		}
		defer gz.Close()
		reader = gz
	}

	if cfg.maxBodyBytes > 0 {
		reader = io.LimitReader(reader, cfg.maxBodyBytes+1)
	}

	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("http: read body: %w", err)
	}
	if cfg.maxBodyBytes > 0 && int64(len(body)) > cfg.maxBodyBytes {
		return nil, ErrBodyTooLarge
	}
	return body, nil
}

// NewDecompressMiddleware returns a RoundTripper middleware that advertises
// Accept-Encoding: gzip (when unset), transparently decodes gzipped response
// bodies, and enforces any configured WithMaxBodyBytes limit.
func NewDecompressMiddleware(opts ...BodyOption) Middleware {
	return func(next http.RoundTripper) http.RoundTripper {
		return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			outReq := req
			if req.Header.Get("Accept-Encoding") == "" {
				outReq = req.Clone(req.Context())
				outReq.Header.Set("Accept-Encoding", "gzip")
			}

			resp, err := next.RoundTrip(outReq)
			if err != nil || resp == nil || resp.Body == nil {
				return resp, err
			}

			cfg := resolveBodyOptions(opts...)

			isGzip := strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip")
			if !isGzip && cfg.maxBodyBytes <= 0 {
				return resp, nil
			}

			body, err := ReadBody(resp, opts...)
			if err != nil {
				return nil, err
			}
			if isGzip {
				resp.Header.Del("Content-Encoding")
				resp.Uncompressed = true
			}
			resp.ContentLength = int64(len(body))
			resp.Body = io.NopCloser(bytes.NewReader(body))
			return resp, nil
		})
	}
}
