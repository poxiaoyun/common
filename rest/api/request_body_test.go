package api_test

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xiaoshiai.cn/common/errors"
	"xiaoshiai.cn/common/rest/api"
)

func TestBodyMapsDecodeAndHeaderErrorsToBadRequest(t *testing.T) {
	cases := []struct {
		name            string
		contentType     string
		contentEncoding string
		body            []byte
		nilBody         bool
		wantCode        int
	}{
		{name: "nil body with nonzero length", contentType: "application/json", nilBody: true, wantCode: http.StatusBadRequest},
		{name: "empty body with unknown length", contentType: "application/json", body: nil, wantCode: http.StatusBadRequest},
		{name: "invalid content type", contentType: "not/valid;=", body: []byte(`{"a":1}`), wantCode: http.StatusBadRequest},
		{name: "invalid gzip body", contentType: "application/json", contentEncoding: "gzip", body: []byte("not-gzip"), wantCode: http.StatusBadRequest},
		{name: "malformed json", contentType: "application/json", body: []byte(`{bad}`), wantCode: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(tc.body))
			if tc.nilBody {
				req.Body = nil
				req.ContentLength = 10
			}
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			if tc.contentEncoding != "" {
				req.Header.Set("Content-Encoding", tc.contentEncoding)
			}
			if !tc.nilBody && tc.body == nil {
				req.ContentLength = -1
			}
			var out map[string]any
			err := api.Body(req, &out)
			if !errors.IsCode(err, tc.wantCode) {
				t.Fatalf("Body() err = %#v, want code %d", err, tc.wantCode)
			}
			if strings.Contains(err.Error(), "invalid character") {
				t.Fatalf("Body() leaked raw decode error: %v", err)
			}
		})
	}
}

func TestBodyPreservesMaxBytesAndCapsCompressedBodies(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"too-long"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Body = http.MaxBytesReader(rec, req.Body, 4)
	var out map[string]any
	if err := api.Body(req, &out); !errors.IsCode(err, http.StatusRequestEntityTooLarge) {
		t.Fatalf("MaxBytesReader err = %#v, want 413", err)
	}

	var compressed bytes.Buffer
	gw := gzip.NewWriter(&compressed)
	_, _ = gw.Write([]byte(`{"data":"`))
	chunk := bytes.Repeat([]byte("a"), 1<<16)
	for range (16<<20)/(1<<16) + 2 {
		_, _ = gw.Write(chunk)
	}
	_, _ = gw.Write([]byte(`"}`))
	_ = gw.Close()

	gzipReq := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(compressed.Bytes()))
	gzipReq.Header.Set("Content-Type", "application/json")
	gzipReq.Header.Set("Content-Encoding", "gzip")
	if err := api.Body(gzipReq, &out); !errors.IsCode(err, http.StatusRequestEntityTooLarge) {
		t.Fatalf("gzip bomb err = %#v, want 413", err)
	}

	hdrRec := httptest.NewRecorder()
	hdrReq := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(compressed.Bytes()))
	hdrReq.Header.Set("Content-Type", "application/json")
	hdrReq.Header.Set("Content-Encoding", "gzip")
	hdrReq.Body = http.MaxBytesReader(hdrRec, hdrReq.Body, 4)
	if err := api.Body(hdrReq, &out); !errors.IsCode(err, http.StatusRequestEntityTooLarge) {
		t.Fatalf("gzip header MaxBytesReader err = %#v, want 413", err)
	}

	badDeflate := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("not-deflate"))
	badDeflate.Header.Set("Content-Type", "application/json")
	badDeflate.Header.Set("Content-Encoding", "deflate")
	if err := api.Body(badDeflate, &out); !errors.IsCode(err, http.StatusBadRequest) {
		t.Fatalf("invalid deflate err = %#v, want 400", err)
	}
	var zBuf bytes.Buffer
	zw := zlib.NewWriter(&zBuf)
	_, _ = zw.Write([]byte(`{"data":"`))
	for range (16<<20)/(1<<16) + 2 {
		_, _ = zw.Write(chunk)
	}
	_, _ = zw.Write([]byte(`"}`))
	_ = zw.Close()
	deflateReq := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(zBuf.Bytes()))
	deflateReq.Header.Set("Content-Type", "application/json")
	deflateReq.Header.Set("Content-Encoding", "deflate")
	if err := api.Body(deflateReq, &out); !errors.IsCode(err, http.StatusRequestEntityTooLarge) {
		t.Fatalf("deflate bomb err = %#v, want 413", err)
	}
}

func TestErrorHandlesTypedNilAndRetryAfter(t *testing.T) {
	rec := httptest.NewRecorder()
	api.Error(rec, errors.NewTooManyRequests("slow down", 12))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "12" {
		t.Fatalf("code=%d Retry-After=%q, want 429 and 12", rec.Code, rec.Header().Get("Retry-After"))
	}
	zeroRec := httptest.NewRecorder()
	api.Error(zeroRec, errors.NewTooManyRequests("no header", 0))
	if zeroRec.Header().Get("Retry-After") != "" {
		t.Fatalf("zero Retry-After = %q, want empty", zeroRec.Header().Get("Retry-After"))
	}
	var nilStatus *errors.Status
	nilRec := httptest.NewRecorder()
	api.Error(nilRec, nilStatus)
	if nilRec.Code != http.StatusInternalServerError {
		t.Fatalf("typed-nil status code = %d, want 500", nilRec.Code)
	}
}
