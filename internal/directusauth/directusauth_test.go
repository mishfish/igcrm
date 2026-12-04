package directusauth

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeDirectus відповідає на /users/me як Directus: good-token → користувач,
// public-token → 200 з data:null (публічна роль), решта → 401.
func fakeDirectus(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users/me" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		switch r.Header.Get("Authorization") {
		case "Bearer good-token":
			io.WriteString(w, `{"data":{"id":"u-1","email":"owner@example.com"}}`)
		case "Bearer public-token":
			io.WriteString(w, `{"data":null}`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"errors":[{"message":"Invalid user credentials."}]}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newMW(baseURL string) *Middleware {
	return &Middleware{BaseURL: baseURL, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func call(t *testing.T, h http.HandlerFunc, auth string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/orders/1/ttn", strings.NewReader(`{}`))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestWrap(t *testing.T) {
	srv := fakeDirectus(t)
	var gotUser User
	next := func(w http.ResponseWriter, r *http.Request) {
		gotUser, _ = FromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}
	h := newMW(srv.URL).Wrap(next)

	cases := []struct {
		name, auth string
		want       int
	}{
		{"valid token", "Bearer good-token", http.StatusOK},
		{"no header", "", http.StatusUnauthorized},
		{"not bearer", "Basic Zm9vOmJhcg==", http.StatusUnauthorized},
		{"empty bearer", "Bearer  ", http.StatusUnauthorized},
		{"rejected by directus", "Bearer bad-token", http.StatusUnauthorized},
		{"public role, no user", "Bearer public-token", http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotUser = User{}
			rec := call(t, h, c.auth)
			if rec.Code != c.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, c.want, rec.Body.String())
			}
			if c.want == http.StatusOK && gotUser.ID != "u-1" {
				t.Fatalf("user not passed to handler: %+v", gotUser)
			}
		})
	}
}

func TestWrap_DirectusDown(t *testing.T) {
	srv := fakeDirectus(t)
	url := srv.URL
	srv.Close()

	called := false
	h := newMW(url).Wrap(func(w http.ResponseWriter, r *http.Request) { called = true })
	rec := call(t, h, "Bearer good-token")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if called {
		t.Fatal("handler must not run when the token could not be verified")
	}
}

func TestWrap_LimitsBody(t *testing.T) {
	srv := fakeDirectus(t)
	var readErr error
	h := newMW(srv.URL).Wrap(func(w http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/orders/1/ttn", strings.NewReader(strings.Repeat("x", maxBody+1)))
	req.Header.Set("Authorization", "Bearer good-token")
	h(httptest.NewRecorder(), req)
	if readErr == nil {
		t.Fatal("expected body size limit error")
	}
}
