// Copyright (c) The webmention project authors.
// SPDX-License-Identifier: BSD-3-Clause

package webmention

import (
	"bufio"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func testServer() (*http.ServeMux, *httptest.Server, func()) {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	cleanup := func() {
		server.Close()
	}
	return mux, server, cleanup
}

func TestClient_SendWebmention(t *testing.T) {
	mux, server, cleanup := testServer()
	defer cleanup()

	source, target := "S", "T"

	mux.HandleFunc("/endpoint", func(w http.ResponseWriter, r *http.Request) {
		if got := r.PostFormValue("source"); got != source {
			t.Errorf("request contained source: %v, want %v", got, source)
		}
		if got := r.PostFormValue("target"); got != target {
			t.Errorf("request contained target: %v, want %v", got, target)
		}
	})

	client := New(nil)
	resp, err := client.SendWebmention(server.URL+"/endpoint", source, target)
	_ = resp.Body.Close()
	if err != nil {
		t.Errorf("SendWebmention returned error: %v", err)
	}

	// ensure 404 response is returned as error
	resp, err = client.SendWebmention(server.URL+"/bad", "", "")
	_ = resp.Body.Close()
	if err == nil {
		t.Errorf("SendWebmention did not return expected error")
	}
}

func TestClient_DiscoverEndpoint(t *testing.T) {
	mux, server, cleanup := testServer()
	defer cleanup()
	client := New(nil)

	// valid request with link
	mux.HandleFunc("/good", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `<link href="/endpoint" rel="webmention">`)
	})

	want := server.URL + "/endpoint" // want absolute URL
	if got, err := client.DiscoverEndpoint(server.URL + "/good"); err != nil {
		t.Errorf("DiscoverEndpoint(%q) returned error: %v", server.URL+"/good", err)
	} else if got != want {
		t.Errorf("DiscoverEndpoint(%q) returned %v, want %v", server.URL+"/good", got, want)
	}

	// valid request with no link
	mux.HandleFunc("/nolink", func(w http.ResponseWriter, r *http.Request) {
	})

	want = ""
	if got, err := client.DiscoverEndpoint(server.URL + "/nolink"); err != ErrNoEndpointFound {
		t.Errorf("DiscoverEndpoint(%q) returned error: %v", server.URL+"/nolink", err)
	} else if got != want {
		t.Errorf("DiscoverEndpoint(%q) returned %v, want %v", server.URL+"/nolink", got, want)
	}

	// empty endpoint is a valid relative URL pointing to the page itself
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `<link href="" rel="webmention">`)
	})

	want = server.URL + "/empty" // want absolute URL
	if got, err := client.DiscoverEndpoint(server.URL + "/empty"); err != nil {
		t.Errorf("DiscoverEndpoint(%q) returned error: %v", server.URL+"/empty", err)
	} else if got != want {
		t.Errorf("DiscoverEndpoint(%q) returned %v, want %v", server.URL+"/empty", got, want)
	}

	// relative endpoint behind a redirect
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("location", "redirect/relative")
		w.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc("/redirect/relative", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("link", "<endpoint>; rel=webmention")
		w.WriteHeader(http.StatusOK)
	})

	want = server.URL + "/redirect/endpoint"
	if got, err := client.DiscoverEndpoint(server.URL + "/redirect"); err != nil {
		t.Errorf("DiscoverEndpoint(%q) returned error: %v", server.URL+"/redirect", err)
	} else if got != want {
		t.Errorf("DiscoverEndpoint(%q) returned %v, want %v", server.URL+"/redirect", got, want)
	}

	// ensure 404 response is returned as error
	if _, err := client.DiscoverEndpoint(server.URL + "/bad"); err == nil {
		t.Errorf("DiscoverEndpoint(%q) did not return expected error", server.URL+"/bad")
	}
}

func TestExtractEndpoint(t *testing.T) {
	tests := []struct {
		resp string // raw response header and body
		want string // wanted endpoint URL
	}{
		{
			`Link: </endpoint>; rel="webmention"

`,
			"/endpoint",
		},
		{
			`
<link href="/endpoint" rel="webmention">`,
			"/endpoint",
		},
		{
			`Link: </endpoint1>; rel="webmention"

<link href="/endpoint2" rel="webmention">`,
			"/endpoint1",
		},
	}

	for _, tt := range tests {
		raw := "HTTP/1.1 200 OK\n" + tt.resp
		resp, err := http.ReadResponse(bufio.NewReader(bytes.NewBufferString(raw)), nil)
		if err != nil {
			t.Errorf("error reading response %q: %v", raw, err)
		}

		if _, got, err := extractEndpoint(resp); err != nil {
			t.Errorf("extractEndpoint(%q) returned error: %v", raw, err)
		} else if got != tt.want {
			t.Errorf("extractEndpoint(%q) returned %v, want %v", raw, got, tt.want)
		}
	}
}

func TestDiscoverLinks(t *testing.T) {
	mux, server, cleanup := testServer()
	defer cleanup()
	client := New(nil)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `<html>
<head><link href="/a"></head>
<body><a href="http://example.com/"></a></body>
</html>`)
	})

	// no selector
	got, err := client.DiscoverLinks(server.URL, "")
	if err != nil {
		t.Errorf("DiscoverLinks returned error: %v", err)
	}
	want := []string{server.URL + "/a", "http://example.com/"}
	if !cmp.Equal(got, want) {
		t.Errorf("DiscoverLinks returned %v, want %v", got, want)
	}

	// with selector
	got, err = client.DiscoverLinks(server.URL, "body")
	if err != nil {
		t.Errorf("DiscoverLinks returned error: %v", err)
	}
	want = []string{"http://example.com/"}
	if !cmp.Equal(got, want) {
		t.Errorf("DiscoverLinks returned %v, want %v", got, want)
	}
}

func TestDiscoverLinksWithBase(t *testing.T) {
	tests := []struct {
		base string
		want string
	}{
		{`<base href="../blog/">`, "https://example.com/blog/entry"},
		{`<base target="_blank"><base href="/first/"><base href="/second/">`, "https://example.com/first/entry"},
		{`<base href="https://other.example/articles/">`, "https://other.example/articles/entry"},
		{`<base href="%">`, "https://example.com/news/entry"},
	}
	for _, tt := range tests {
		buf := bytes.NewBufferString(tt.base + `<main><a href="entry"></a><a href="https://example.org/"></a></main>`)
		got, err := DiscoverLinksFromReader(buf, "https://example.com/news/post", "main")
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff([]string{tt.want, "https://example.org/"}, got); diff != "" {
			t.Errorf("base %q (-want +got):\n%s", tt.base, diff)
		}
	}
}

func TestDiscoverEndpointWithBase(t *testing.T) {
	mux, server, cleanup := testServer()
	defer cleanup()
	mux.HandleFunc("/article", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `<base href="/blog/"><link rel="webmention" href="receiver">`)
	})
	got, err := New(nil).DiscoverEndpoint(server.URL + "/article")
	if err != nil {
		t.Fatal(err)
	}
	if want := server.URL + "/blog/receiver"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDiscoverLinksWithBaseAfterRedirect(t *testing.T) {
	mux, server, cleanup := testServer()
	defer cleanup()
	mux.Handle("/go", http.RedirectHandler("/posts/view", http.StatusFound))
	mux.HandleFunc("/posts/view", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `<base href="assets/"><a href="entry">post</a>`)
	})

	got, err := New(nil).DiscoverLinks(server.URL+"/go", "")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{server.URL + "/posts/assets/entry"}, got); diff != "" {
		t.Errorf("links after redirect (-want +got):\n%s", diff)
	}
}
