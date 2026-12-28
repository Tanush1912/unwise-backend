package handlers

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/services"

	"encoding/csv"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

type CreateGroupRequest struct {
	Name     string           `json:"name"`
	Type     models.GroupType `json:"type"`
	Currency string           `json:"currency"`
	// MemberEmails can also have the IDs of people they know already.
	MemberEmails []string `json:"member_emails"`
	// Guests are people without an account, by name.
	Guests []string `json:"guests"`
}

type UpdateGroupRequest struct {
	// Either can be left out.
	Name string           `json:"name"`
	Type models.GroupType `json:"type"`
}

// pickedType is empty when nothing, or nothing that exists, was picked.
func pickedType(t models.GroupType) models.GroupType {
	switch t = models.GroupType(strings.ToUpper(string(t))); t {
	case models.GroupTypeTrip, models.GroupTypeHome, models.GroupTypeCouple, models.GroupTypeOther:
		return t
	}
	return ""
}

type AddMemberRequest struct {
	// Email can also be the ID of someone they know already.
	Email string `json:"email"`
}

type AddPlaceholderMemberRequest struct {
	Name string `json:"name"`
}

type UpdateDefaultCurrencyRequest struct {
	Currency string `json:"currency"`
}

func (h *Handlers) GetGroups(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groups, err := h.groupService.GetDetailedByUserID(r.Context(), userID)
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, groups)
}

func (h *Handlers) GetGroup(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if groupID == "" {
		handleError(w, apperrors.MissingRequiredField("Group ID"))
		return
	}

	group, err := h.groupService.GetByID(r.Context(), groupID, userID)
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, group)
}

func (h *Handlers) CreateGroup(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	var req CreateGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		handleError(w, apperrors.MissingRequiredField("Group name"))
		return
	}
	if len(name) < services.MinGroupNameLength || len(name) > services.MaxGroupNameLength {
		handleError(w, apperrors.InvalidRequest(fmt.Sprintf("Group name must be between %d and %d characters.", services.MinGroupNameLength, services.MaxGroupNameLength)))
		return
	}

	group, err := h.groupService.Create(r.Context(), userID, name, pickedType(req.Type), strings.TrimSpace(strings.ToUpper(req.Currency)), req.MemberEmails, req.Guests)
	if err != nil {
		handleError(w, err)
		return
	}

	zap.L().Info("Group created", zap.String("group_id", group.ID), zap.String("creator_id", userID))

	respondJSON(w, http.StatusCreated, group)
}

func (h *Handlers) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if _, err := uuid.Parse(groupID); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid Group ID format."))
		return
	}

	var req UpdateGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}

	name, groupType := strings.TrimSpace(req.Name), pickedType(req.Type)
	if req.Type != "" && groupType == "" {
		handleError(w, apperrors.InvalidRequest("Unknown group type."))
		return
	}
	if name == "" && groupType == "" {
		handleError(w, apperrors.MissingRequiredField("Group name"))
		return
	}
	if name != "" && (len(name) < services.MinGroupNameLength || len(name) > services.MaxGroupNameLength) {
		handleError(w, apperrors.InvalidRequest(fmt.Sprintf("Group name must be between %d and %d characters.", services.MinGroupNameLength, services.MaxGroupNameLength)))
		return
	}

	group, err := h.groupService.Update(r.Context(), groupID, userID, name, groupType)
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, group)
}

func (h *Handlers) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if groupID == "" {
		handleError(w, apperrors.MissingRequiredField("Group ID"))
		return
	}

	if err := h.groupService.Delete(r.Context(), groupID, userID); err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, map[string]string{"message": "Group deleted successfully"})
}

func (h *Handlers) AddMember(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if _, err := uuid.Parse(groupID); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid Group ID format."))
		return
	}

	var req AddMemberRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}

	if strings.TrimSpace(req.Email) == "" {
		handleError(w, apperrors.MissingRequiredField("Email"))
		return
	}

	if err := h.groupService.AddMember(r.Context(), groupID, userID, req.Email); err != nil {
		handleError(w, err)
		return
	}

	zap.L().Info("Member added to group", zap.String("group_id", groupID))

	respondJSON(w, http.StatusOK, map[string]string{"message": "Member added successfully"})
}

func (h *Handlers) AddPlaceholderMember(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	groupID := chi.URLParam(r, "groupID")
	if _, err := uuid.Parse(groupID); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid Group ID format."))
		return
	}

	var req AddPlaceholderMemberRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		handleError(w, apperrors.MissingRequiredField("Name"))
		return
	}
	if len(name) < services.MinGroupNameLength || len(name) > services.MaxGroupNameLength {
		handleError(w, apperrors.InvalidRequest(fmt.Sprintf("Name must be between %d and %d characters.", services.MinGroupNameLength, services.MaxGroupNameLength)))
		return
	}

	if err := h.groupService.AddPlaceholderMember(r.Context(), groupID, userID, req.Name); err != nil {
		handleError(w, err)
		return
	}

	zap.L().Info("Placeholder member added to group", zap.String("group_id", groupID), zap.String("name", name))

	respondJSON(w, http.StatusCreated, map[string]string{"message": "Placeholder member added successfully"})
}

func (h *Handlers) RemoveMember(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	memberID := chi.URLParam(r, "userID")

	if groupID == "" {
		handleError(w, apperrors.MissingRequiredField("Group ID"))
		return
	}
	if memberID == "" {
		handleError(w, apperrors.MissingRequiredField("Member ID"))
		return
	}

	if err := h.groupService.RemoveMember(r.Context(), groupID, userID, memberID); err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, map[string]string{"message": "Member removed successfully"})
}

func (h *Handlers) GetTransactions(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if groupID == "" {
		handleError(w, apperrors.MissingRequiredField("Group ID"))
		return
	}

	transactions, err := h.groupService.GetTransactions(r.Context(), groupID, userID)
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, transactions)
}

type SettleUpRequest struct {
	PayerID    string  `json:"payer_id"`
	ReceiverID string  `json:"receiver_id"`
	Amount     float64 `json:"amount"`
	Currency   string  `json:"currency"`
	// Settles debts exactly as shown on screen, together. Used instead of the fields above,
	// which record a payment of any size.
	Payments []models.Settlement `json:"payments"`
	// What the payer was owed (or owed, below zero) on the screen where this was typed.
	PayerNet *float64 `json:"payer_net"`
	// The phone's time. Only its time zone counts: the server does not know which day it is there.
	At *time.Time `json:"at"`
}

func (h *Handlers) SettleUp(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	groupID := chi.URLParam(r, "groupID")
	if _, err := uuid.Parse(groupID); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid Group ID format."))
		return
	}

	var req SettleUpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}

	payments := req.Payments
	if len(payments) == 0 {
		payments = []models.Settlement{{FromUserID: req.PayerID, ToUserID: req.ReceiverID, Amount: req.Amount, Currency: req.Currency}}
	}

	expenses, err := h.groupService.CreateSettlements(r.Context(), groupID, userID, payments, len(req.Payments) > 0, req.PayerNet, req.At)
	if err != nil {
		handleError(w, err)
		return
	}

	if len(req.Payments) == 0 {
		respondJSON(w, http.StatusCreated, expenses[0])
		return
	}
	respondJSON(w, http.StatusCreated, expenses)
}

func (h *Handlers) GetSettlements(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if groupID == "" {
		handleError(w, apperrors.MissingRequiredField("Group ID"))
		return
	}

	settlements, err := h.settlementService.CalculateSettlements(r.Context(), groupID, userID)
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, settlements)
}

func (h *Handlers) GetBalances(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if groupID == "" {
		handleError(w, apperrors.MissingRequiredField("Group ID"))
		return
	}

	balances, err := h.groupService.GetBalancesEdgeList(r.Context(), groupID, userID, strings.ToUpper(r.URL.Query().Get("convert_to")))
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, balances)
}

func (h *Handlers) ExportGroupCSV(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if groupID == "" {
		handleError(w, apperrors.MissingRequiredField("Group ID"))
		return
	}

	transactions, err := h.groupService.GetTransactions(r.Context(), groupID, userID)
	if err != nil {
		handleError(w, err)
		return
	}

	group, err := h.groupService.GetByID(r.Context(), groupID, userID)
	if err != nil {
		handleError(w, err)
		return
	}
	names := map[string]string{}
	for _, member := range group.Members {
		names[member.ID] = member.Name
	}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment;filename=group_export.csv")

	writer := csv.NewWriter(w)
	defer writer.Flush()

	header := []string{"Date", "Description", "Category", "Cost", "Currency", "Paid By", "Your Share", "You Sent", "You Received"}
	if err := writer.Write(header); err != nil {
		handleError(w, apperrors.InternalError(err))
		return
	}

	for _, t := range transactions {
		paidBy := "Unknown"
		if len(t.Payers) > 1 {
			parts := []string{}
			for _, payer := range t.Payers {
				parts = append(parts, fmt.Sprintf("%s %.2f", cmp.Or(names[payer.UserID], "Someone who left"), payer.AmountPaid))
			}
			paidBy = strings.Join(parts, ", ")
		} else if t.PaidByUser != nil {
			paidBy = t.PaidByUser.Name
		}

		// A payment is not spending, so the shares can be added up.
		money := func(amount float64) string {
			if amount == 0 {
				return ""
			}
			return strconv.FormatFloat(amount, 'f', 2, 64)
		}
		share, sent, received := strconv.FormatFloat(t.UserShare, 'f', 2, 64), "", ""
		if t.Category != models.TransactionCategoryExpense {
			paid, got := 0.0, 0.0
			for _, payer := range t.Payers {
				if payer.UserID == userID {
					paid += payer.AmountPaid
				}
			}
			for _, split := range t.Splits {
				if split.UserID == userID {
					got += split.Amount
				}
			}
			share, sent, received = "", money(paid), money(got)
		}

		record := []string{
			t.Date,
			plainCell(t.Description),
			string(t.Category),
			strconv.FormatFloat(t.TotalAmount, 'f', 2, 64),
			t.Currency,
			plainCell(paidBy),
			share,
			sent,
			received,
		}
		if err := writer.Write(record); err != nil {
			handleError(w, apperrors.InternalError(err))
			return
		}
	}
}

// SetCouple makes two members settle together, or separates them.
func (h *Handlers) SetCouple(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		Members    [2]string `json:"members"`
		IsTogether bool      `json:"is_together"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}
	respond(w, success, h.groupService.SetCouple(r.Context(), chi.URLParam(r, "groupID"), userID, req.Members[0], req.Members[1], req.IsTogether))
}

func (h *Handlers) SetDefaultSplit(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		Split *models.DefaultSplit `json:"split"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}
	err = h.groupService.SetDefaultSplit(r.Context(), chi.URLParam(r, "groupID"), userID, req.Split)
	respond(w, map[string]bool{"success": true}, err)
}

func (h *Handlers) UpdateDefaultCurrency(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	groupID := chi.URLParam(r, "groupID")
	if groupID == "" {
		handleError(w, apperrors.MissingRequiredField("Group ID"))
		return
	}

	var req UpdateDefaultCurrencyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}

	currency := strings.TrimSpace(strings.ToUpper(req.Currency))
	if currency == "" {
		handleError(w, apperrors.MissingRequiredField("Currency"))
		return
	}

	group, err := h.groupService.UpdateDefaultCurrency(r.Context(), groupID, userID, currency)
	if err != nil {
		handleError(w, err)
		return
	}

	zap.L().Info("Group default currency updated", zap.String("group_id", groupID), zap.String("currency", currency))

	respondJSON(w, http.StatusOK, group)
}
