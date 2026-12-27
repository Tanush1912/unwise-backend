package handlers

import (
	"encoding/json"
	"io"
	"net/http"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

// maxTicketUpload is for all pages together.
const maxTicketUpload = 9 << 20

type TicketHandlers struct {
	ticketService *services.TicketService
}

func NewTicketHandlers(ticketService *services.TicketService) *TicketHandlers {
	return &TicketHandlers{ticketService: ticketService}
}

func (h *TicketHandlers) RegisterRoutes(r chi.Router) {
	r.Get("/groups/{groupID}/tickets", h.list)
	r.Post("/groups/{groupID}/tickets", h.add)
	r.Put("/tickets/{id}", h.change)
	r.Delete("/tickets/{id}", h.delete)
}

func (h *TicketHandlers) list(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	tickets, err := h.ticketService.ByGroup(r.Context(), chi.URLParam(r, "groupID"), userID)
	respond(w, tickets, err)
}

func (h *TicketHandlers) add(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTicketUpload)
	if err := r.ParseMultipartForm(maxTicketUpload); err != nil {
		handleError(w, apperrors.InvalidRequest("This file is too large, or did not arrive in one piece."))
		return
	}
	defer r.MultipartForm.RemoveAll()
	var ticket models.Ticket
	if err := json.Unmarshal([]byte(r.FormValue("ticket")), &ticket); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}
	ticket.UserID = userID
	pages := [][]byte{}
	for _, header := range r.MultipartForm.File["page"] {
		file, err := header.Open()
		if err != nil {
			handleError(w, apperrors.InternalError(err))
			return
		}
		page, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			handleError(w, apperrors.InternalError(err))
			return
		}
		pages = append(pages, page)
	}
	respond(w, success, h.ticketService.Add(r.Context(), chi.URLParam(r, "groupID"), ticket, pages))
}

func (h *TicketHandlers) change(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var ticket models.Ticket
	if err := decodeOptional(r, &ticket); err != nil {
		handleError(w, err)
		return
	}
	ticket.ID = chi.URLParam(r, "id")
	respond(w, success, h.ticketService.Change(r.Context(), userID, ticket))
}

func (h *TicketHandlers) delete(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	respond(w, success, h.ticketService.Delete(r.Context(), chi.URLParam(r, "id"), userID))
}
