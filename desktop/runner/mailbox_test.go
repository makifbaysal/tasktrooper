package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The control plane refuses a chunk over 4 MiB, so a large answer has to go
// up in pieces and arrive whole, in order.
func TestALargeAnswerIsPostedInPieces(t *testing.T) {
	var got bytes.Buffer
	var seqs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/body") {
			b, _ := io.ReadAll(r.Body)
			if len(b) > maxBodyPost {
				http.Error(w, "bad chunk", http.StatusBadRequest)
				return
			}
			seqs = append(seqs, r.URL.Query().Get("seq"))
			got.Write(b)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	want := bytes.Repeat([]byte("0123456789abcdef"), (5<<20)/16)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(want) })
	client := &mailboxClient{base: srv.URL + "/", http: srv.Client()}
	serveMailboxCall(context.Background(), client, handler, mailboxCall{ID: "c1", Method: http.MethodPost, Path: "/x"})

	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("the control plane got %d bytes, want %d", got.Len(), len(want))
	}
	if strings.Join(seqs, ",") != "0,1,2,3,4" {
		t.Fatalf("seqs = %v, want 0..4", seqs)
	}
}
