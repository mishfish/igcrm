// Package directusauth пускає до ручок igcrm тільки запити з дійсним токеном Directus.
//
// Токен перевіряє сам Directus (GET /users/me у внутрішній docker-мережі), тож
// окремих секретів чи власної системи користувачів у Go-сервісі немає: хто може
// увійти в Directus, той може й викликати ці ручки (мобільний застосунок шле той
// самий access-токен, з яким ходить у Directus API).
package directusauth

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Middleware загортає ручки в перевірку Bearer-токена через Directus.
type Middleware struct {
	// BaseURL — внутрішня адреса Directus, напр. http://directus:8055.
	BaseURL string
	Client  *http.Client
	Log     *slog.Logger
}

type ctxKey struct{}

// User — хто викликав ручку (для логів).
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// FromContext повертає користувача Directus, якого пропустив Wrap.
func FromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(ctxKey{}).(User)
	return u, ok
}

// maxBody — ручки за цим middleware приймають крихітний JSON; більше не читаємо.
const maxBody = 4 << 10

// Wrap пропускає запит далі лише з токеном, який Directus визнає дійсним.
func (m *Middleware) Wrap(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || strings.TrimSpace(token) == "" {
			writeError(w, http.StatusUnauthorized, "потрібен токен Directus")
			return
		}

		u, status := m.verify(r.Context(), token)
		switch status {
		case http.StatusOK:
		case http.StatusUnauthorized:
			// той самий код, що й у Directus: клієнт оновить токен і повторить
			writeError(w, http.StatusUnauthorized, "токен Directus недійсний або прострочений")
			return
		default:
			writeError(w, http.StatusBadGateway, "не вдалося перевірити токен у Directus")
			return
		}

		m.Log.Info("api call", "method", r.Method, "path", r.URL.Path, "directus_user", u.Email)
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	}
}

// verify повертає 200 і користувача, 401 для недійсного токена, 502 — якщо Directus недоступний.
func (m *Middleware) verify(ctx context.Context, token string) (User, int) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(m.BaseURL, "/")+"/users/me?fields=id,email", nil)
	if err != nil {
		return User{}, http.StatusBadGateway
	}
	req.Header.Set("Authorization", "Bearer "+token)

	client := m.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		m.Log.Error("directus auth: request failed", "err", err)
		return User{}, http.StatusBadGateway
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return User{}, http.StatusUnauthorized
	default:
		m.Log.Error("directus auth: unexpected status", "status", resp.StatusCode)
		return User{}, http.StatusBadGateway
	}

	var body struct {
		Data User `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.Data.ID == "" {
		// /users/me з публічною роллю може віддати 200 з data: null — це не вхід
		return User{}, http.StatusUnauthorized
	}
	return body.Data, http.StatusOK
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
