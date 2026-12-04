package shipping

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
)

// Handler — HTTP-ручка для POST /orders/{id}/ttn.
// Сервіс не виставлений у Caddy назовні: його смикає лише Directus (Manual Flow)
// з тієї ж docker-мережі, тож додаткової автентифікації тут немає.
type Handler struct {
	Service *Service
	Log     *slog.Logger
}

const (
	maxWeightKg         = 1000.0
	maxDeclaredValueUAH = 1000000.0
)

type createTTNRequest struct {
	Weight        float64 `json:"weight"`
	DeclaredValue float64 `json:"declared_value"`
}

// CreateTTN обробляє POST /orders/{id}/ttn.
func (h *Handler) CreateTTN(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "невірний id замовлення")
		return
	}

	var req createTTNRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "невірне тіло запиту: "+err.Error())
		return
	}
	if req.Weight <= 0 {
		writeError(w, http.StatusBadRequest, "вага має бути більшою за нуль")
		return
	}
	// Ті самі межі, що й у Telegram-бота: ручка доступна ззовні через /api/*.
	// NaN/Inf у JSON не закодувати, а 1e400 падає ще на Decode.
	if req.Weight > maxWeightKg {
		writeError(w, http.StatusBadRequest, "вага завелика (максимум 1000 кг)")
		return
	}
	if req.DeclaredValue < 0 || req.DeclaredValue > maxDeclaredValueUAH {
		writeError(w, http.StatusBadRequest, "оголошена вартість поза межами 0–1 000 000 грн")
		return
	}

	ttn, err := h.Service.CreateTTN(r.Context(), id, req.Weight, req.DeclaredValue)
	if err != nil {
		h.Log.Error("create ttn failed", "order_id", id, "err", err)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"ttn": ttn})
}

// DeleteTTN обробляє DELETE /orders/{id}/ttn — скасовує ТТН, поки її не занесли на відділення.
func (h *Handler) DeleteTTN(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "невірний id замовлення")
		return
	}

	if err := h.Service.DeleteTTN(r.Context(), id); err != nil {
		h.Log.Error("delete ttn failed", "order_id", id, "err", err)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"deleted": true})
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
