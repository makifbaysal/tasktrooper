package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

func TestHelloClock(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ans := helloAnswer{HelloIntervalSeconds: 1800, IdleHelloIntervalSeconds: 86400}

	t.Run("listening: only the idle interval counts, in wall time", func(t *testing.T) {
		c := newHelloClock(ans, t0)
		for m := 1; m < 24*60; m++ {
			if c.due(t0.Add(time.Duration(m)*time.Minute), m%5 == 0) {
				t.Fatalf("hello after %d minutes while listening", m)
			}
		}
		if !c.due(t0.Add(24*time.Hour), true) {
			t.Fatal("no hello at the idle interval")
		}
	})
	t.Run("not listening: every half hour", func(t *testing.T) {
		c := newHelloClock(ans, t0)
		n := 0
		for m := 1; m <= 120; m++ {
			if c.due(t0.Add(time.Duration(m)*time.Minute), false) {
				n++
			}
		}
		if n != 4 {
			t.Fatalf("%d hellos in two hours, want 4", n)
		}
	})
	t.Run("a night asleep is not a page that went away", func(t *testing.T) {
		c := newHelloClock(ans, t0)
		if c.due(t0.Add(9*time.Hour), false) {
			t.Fatal("hello on the first tick after sleep")
		}
	})
	t.Run("no idle interval: the plain one", func(t *testing.T) {
		c := newHelloClock(helloAnswer{HelloIntervalSeconds: 5}, t0)
		if c.tick != 5*time.Second || !c.due(t0.Add(5*time.Second), true) {
			t.Fatal("a short interval must be kept as it is")
		}
	})
}
