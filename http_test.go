package brotli

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

func TestGzipLevelForBrotliLevel(t *testing.T) {
	tests := []struct {
		level int
		want  int
	}{
		{-1, gzip.BestSpeed},
		{BestSpeed, gzip.BestSpeed},
		{1, gzip.BestSpeed},
		{6, 6},
		{9, gzip.BestCompression},
		{BestCompression, gzip.BestCompression},
	}

	for _, tt := range tests {
		if got := gzipLevelForBrotliLevel(tt.level); got != tt.want {
			t.Errorf("gzipLevelForBrotliLevel(%d)=%d, want %d", tt.level, got, tt.want)
		}
	}
}

func TestHTTPCompressorGzipFallback(t *testing.T) {
	input := bytes.Repeat([]byte("http gzip payload "), 64)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()

	w, err := HTTPCompressor(rec, req, BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(input); err != nil {
		t.Fatalf("Write() error: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding=%q, want gzip", got)
	}
	if got := rec.Header().Get("Vary"); got != "Accept-Encoding" {
		t.Fatalf("Vary=%q, want Accept-Encoding", got)
	}

	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader() error: %v", err)
	}
	defer zr.Close()

	output, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if !bytes.Equal(output, input) {
		t.Fatal("gzip output did not round trip")
	}
}

func TestHTTPCompressorRejectsUnacceptable(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "identity;q=0, *;q=0")
	rec := httptest.NewRecorder()

	w, err := HTTPCompressor(rec, req, DefaultCompression)
	if !errors.Is(err, ErrNoAcceptableEncoding) {
		t.Fatalf("HTTPCompressor() error = %v, want %v", err, ErrNoAcceptableEncoding)
	}
	if w != nil {
		t.Fatal("HTTPCompressor() returned a writer with an unacceptable encoding")
	}
	if got := rec.Header().Get("Vary"); got != "Accept-Encoding" {
		t.Fatalf("Vary=%q, want Accept-Encoding", got)
	}
}

func TestHTTPCompressorBrotli(t *testing.T) {
	input := bytes.Repeat([]byte("strict brotli "), 64)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "br")
	rec := httptest.NewRecorder()

	w, err := HTTPCompressor(rec, req, DefaultCompression)
	if err != nil {
		t.Fatalf("HTTPCompressor() error: %v", err)
	}
	if _, err := w.Write(input); err != nil {
		t.Fatalf("Write() error: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "br" {
		t.Fatalf("Content-Encoding=%q, want br", got)
	}
	output, err := io.ReadAll(NewReader(bytes.NewReader(rec.Body.Bytes())))
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if !bytes.Equal(output, input) {
		t.Fatal("brotli output did not round trip")
	}
}

func TestHTTPCompressorRepresentationHeaders(t *testing.T) {
	for _, coding := range []string{"br", "gzip", "identity"} {
		t.Run(coding, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("Accept-Encoding", coding)
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Length", "5")
			rec.Header().Set("ETag", `"plain"`)
			w, err := HTTPCompressor(rec, req, 2)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, "hello"); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			h := rec.Result().Header
			length, tag := "5", `"plain"`
			if coding != "identity" {
				length, tag = "", `W/"plain"`
			}
			if h.Get("Content-Length") != length || h.Get("ETag") != tag {
				t.Fatal(h)
			}
		})
	}
}

func TestHTTPCompressorIdentity(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	w, err := HTTPCompressor(rec, req, DefaultCompression)
	if err != nil {
		t.Fatalf("HTTPCompressor() error: %v", err)
	}
	if _, err := w.Write([]byte("identity")); err != nil {
		t.Fatalf("Write() error: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("Content-Encoding=%q, want empty", got)
	}
}

func TestHTTPCompressorVary(t *testing.T) {
	for _, tt := range []struct {
		name string
		vary []string
		want []string
	}{
		{"absent", nil, []string{"Accept-Encoding"}},
		{"other field", []string{"Accept-Language"}, []string{"Accept-Language", "Accept-Encoding"}},
		{"substring", []string{"X-Accept-Encoding"}, []string{"X-Accept-Encoding", "Accept-Encoding"}},
		{"comma tokens", []string{"Accept-Language, aCcEpT-EnCoDiNg"}, []string{"Accept-Language, aCcEpT-EnCoDiNg"}},
		{"multiple lines", []string{"Accept-Language", "Accept-Encoding"}, []string{"Accept-Language", "Accept-Encoding"}},
		{"wildcard", []string{"*"}, []string{"*"}},
		{"wildcard second line", []string{"Accept-Language", "Origin, *"}, []string{"Accept-Language", "Origin, *"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			rec := httptest.NewRecorder()
			for _, v := range tt.vary {
				rec.Header().Add("Vary", v)
			}
			w, err := HTTPCompressor(rec, req, DefaultCompression)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if got := rec.Header().Values("Vary"); !slices.Equal(got, tt.want) {
				t.Fatalf("Vary = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHTTPCompressorUsesRFCSemantics(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{"identity wins", "identity;q=0.9, gzip;q=0.5", ""},
		{"case insensitive", "BR", "br"},
		{"uppercase quality", "br;Q=1", "br"},
		{"mixed quality case", "br;Q=0.1, gzip;q=0.8", "gzip"},
		{"uppercase zero quality", "br;Q=0, gzip;q=0.8", "gzip"},
		{"uppercase identity quality", "br;q=0.5, identity;Q=1", ""},
		{"invalid uppercase quality", "br;Q=1.5, gzip;q=1", "gzip"},
		{"malformed element skipped", "br;q=bogus, gzip", "gzip"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Encoding", tt.header)
			rec := httptest.NewRecorder()

			w, err := HTTPCompressor(rec, req, DefaultCompression)
			if err != nil {
				t.Fatalf("HTTPCompressor() error: %v", err)
			}
			if _, err := w.Write([]byte("payload")); err != nil {
				t.Fatalf("Write() error: %v", err)
			}
			if err := w.Close(); err != nil {
				t.Fatalf("Close() error: %v", err)
			}
			if got := rec.Header().Get("Content-Encoding"); got != tt.want {
				t.Fatalf("Content-Encoding=%q, want %q", got, tt.want)
			}
		})
	}
}

func TestHTTPPoolSafety(t *testing.T) {
	input := []byte("http pool safety payload http pool safety payload http pool safety payload")

	// Launch concurrent goroutines compressing different inputs via HTTPCompressor
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Encoding", "br")
			rec := httptest.NewRecorder()

			w, err := HTTPCompressor(rec, req, DefaultCompression)
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := w.Write(input); err != nil {
				t.Errorf("routine %d Write() error: %v", id, err)
				return
			}
			if err := w.Close(); err != nil {
				t.Errorf("routine %d Close() error: %v", id, err)
				return
			}

			if got := rec.Header().Get("Content-Encoding"); got != "br" {
				t.Errorf("routine %d Content-Encoding=%q, want br", id, got)
				return
			}

			// Decompress to verify correctness
			reader := NewReader(bytes.NewReader(rec.Body.Bytes()))
			output, err := io.ReadAll(reader)
			if err != nil {
				t.Errorf("routine %d ReadAll() error: %v", id, err)
				return
			}
			if !bytes.Equal(output, input) {
				t.Errorf("routine %d output did not round trip", id)
			}
		}(i)
	}
	wg.Wait()
}

func BenchmarkHTTPResponseCompression(b *testing.B) {
	input := bytes.Repeat([]byte("benchmark http payload content "), 100)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "br")

	for b.Loop() {
		rec := httptest.NewRecorder()
		w, err := HTTPCompressor(rec, req, DefaultCompression)
		if err != nil {
			b.Fatal(err)
		}
		w.Write(input)
		w.Close()
	}
}

func BenchmarkHTTPCompressorVary(b *testing.B) {
	for _, tc := range []struct {
		name string
		vary []string
	}{
		{"single", []string{"Accept-Encoding"}},
		{"comma_list", []string{"Origin, Accept-Encoding"}},
		{"multiple_lines", []string{"Origin", "Accept-Encoding"}},
		{"wildcard", []string{"*"}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			rec := httptest.NewRecorder()
			for _, value := range tc.vary {
				rec.Header().Add("Vary", value)
			}
			b.ReportAllocs()
			for b.Loop() {
				w, err := HTTPCompressor(rec, req, DefaultCompression)
				if err != nil {
					b.Fatal(err)
				}
				if err := w.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkHTTPResponseCompressionNoPool(b *testing.B) {
	input := bytes.Repeat([]byte("benchmark http payload content "), 100)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "br")

	for b.Loop() {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Encoding", "br")
		w := NewWriterLevel(rec, DefaultCompression)
		w.Write(input)
		w.Close()
	}
}

func TestNegotiateContentEncoding(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{"no header", "", "identity"},
		{"brotli", "br", "br"},
		{"gzip", "gzip", "gzip"},
		{"both prefer brotli", "gzip, br", "br"},
		{"brotli higher q", "gzip;q=0.5, br;q=0.9", "br"},
		{"gzip higher q", "gzip;q=0.9, br;q=0.5", "gzip"},
		{"wildcard", "*", "br"},
		{"identity excluded", "identity;q=0", ""},
		{"identity excluded brotli", "identity;q=0, br;q=0.5", "br"},
		{"identity preferred", "identity;q=0.9, gzip;q=0.5", "identity"},
		{"wildcard skips explicit zero", "br;q=0, *;q=1", "gzip"},
		{"case insensitive", "BR", "br"},
		{"all excluded", "identity;q=0, *;q=0", ""},
		{"offered coding beats implicit identity", "gzip;q=0.5", "gzip"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.header != "" {
				req.Header.Set("Accept-Encoding", tt.header)
			}
			if got := negotiateContentEncoding(req, []string{"br", "gzip"}); got != tt.want {
				t.Fatalf("negotiateContentEncoding(%q) = %q, want %q", tt.header, got, tt.want)
			}
		})
	}
}

func TestParseAcceptSkipsMalformedElement(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "br;q=bogus, gzip;q=0.8")
	if got := negotiateContentEncoding(req, []string{"br", "gzip"}); got != "gzip" {
		t.Fatalf("negotiateContentEncoding() = %q, want gzip", got)
	}
}

func TestParseAcceptSkipsMalformedToken(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", ", br;q=0.5")
	if got := negotiateContentEncoding(req, []string{"br", "gzip"}); got != "br" {
		t.Fatalf("negotiateContentEncoding() = %q, want br", got)
	}
}

func TestExpectQuality(t *testing.T) {
	tests := []struct {
		input string
		want  float64
	}{
		{"1", 1},
		{"0", 0},
		{"0.5", 0.5},
		{"1.000", 1},
		{"1.5", -1},
		{"0.1234", -1},
		{"0.5x", -1},
		{"0.5;q=1", -1},
	}
	for _, tt := range tests {
		if got, _ := expectQuality(tt.input); got != tt.want {
			t.Errorf("expectQuality(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}
