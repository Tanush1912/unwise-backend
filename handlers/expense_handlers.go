package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/services"

	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

type CreateExpenseRequest struct {
	// Made up by the form and kept when it tries again.
	ID              string                     `json:"id"`
	GroupID         string                     `json:"group_id"`
	TotalAmount     float64                    `json:"total_amount"`
	Currency        string                     `json:"currency"`
	Description     string                     `json:"description"`
	ReceiptImageURL *string                    `json:"receipt_image_url,omitempty"`
	Type            models.ExpenseType         `json:"split_method"`
	Category        models.TransactionCategory `json:"type"`
	Tax             float64                    `json:"tax"`
	CGST            float64                    `json:"cgst"`
	SGST            float64                    `json:"sgst"`
	ServiceCharge   float64                    `json:"service_charge"`
	Payers          []models.ExpensePayer      `json:"payers,omitempty"`
	PaidByUserID    *string                    `json:"paid_by_user_id,omitempty"`
	Splits          []models.ExpenseSplit      `json:"splits"`
	ReceiptItems    []ReceiptItemRequest       `json:"receipt_items,omitempty"`
	Adjustments     []models.Adjustment        `json:"adjustments,omitempty"`
	Date            *time.Time                 `json:"date,omitempty"`
	// Leave it out to save the expense even if the live tab has changed.
	TabVersion        *int `json:"tab_version,omitempty"`
	KnowsSharedPlates bool `json:"knows_shared_plates,omitempty"`
}

type ReceiptItemRequest struct {
	// Set when the line was on the bill already.
	ID         string   `json:"id,omitempty"`
	Name       string   `json:"name"`
	Price      float64  `json:"price"`
	AssignedTo []string `json:"assigned_to"`
}

type UpdateExpenseRequest struct {
	// The updated_at of the version being edited.
	Version         time.Time                  `json:"version"`
	TotalAmount     float64                    `json:"total_amount"`
	Currency        string                     `json:"currency"`
	Description     string                     `json:"description"`
	ReceiptImageURL *string                    `json:"receipt_image_url,omitempty"`
	Type            models.ExpenseType         `json:"split_method"`
	Category        models.TransactionCategory `json:"type"`
	Tax             float64                    `json:"tax"`
	CGST            float64                    `json:"cgst"`
	SGST            float64                    `json:"sgst"`
	ServiceCharge   float64                    `json:"service_charge"`
	Payers          []models.ExpensePayer      `json:"payers,omitempty"`
	PaidByUserID    *string                    `json:"paid_by_user_id,omitempty"`
	Splits          []models.ExpenseSplit      `json:"splits"`
	ReceiptItems    []ReceiptItemRequest       `json:"receipt_items,omitempty"`
	Adjustments     []models.Adjustment        `json:"adjustments,omitempty"`
	Date            *time.Time                 `json:"date,omitempty"`
}

func (h *Handlers) GetExpenses(w http.ResponseWriter, r *http.Request) {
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

	expenses, err := h.expenseService.GetByGroupID(r.Context(), groupID, userID)
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, expenses)
}

func (h *Handlers) GetExpense(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	expenseID := chi.URLParam(r, "expenseID")
	if expenseID == "" {
		handleError(w, apperrors.MissingRequiredField("Expense ID"))
		return
	}

	expense, err := h.expenseService.GetByID(r.Context(), expenseID, userID)
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, expense)
}

func (h *Handlers) CreateExpense(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	var req CreateExpenseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON."))
		return
	}

	if _, err := uuid.Parse(req.GroupID); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid Group ID format. Must be a valid UUID."))
		return
	}
	if req.ID != "" && uuid.Validate(req.ID) != nil {
		handleError(w, apperrors.InvalidRequest("Invalid Expense ID format."))
		return
	}
	if req.TotalAmount <= 0 {
		handleError(w, apperrors.InvalidAmount("Total amount must be greater than zero."))
		return
	}

	if req.Category != models.TransactionCategoryPayment && req.Category != models.TransactionCategoryRepayment {
		desc := strings.TrimSpace(req.Description)
		if desc == "" {
			handleError(w, apperrors.MissingRequiredField("Description"))
			return
		}
		if utf8.RuneCountInString(desc) > services.MaxDescriptionLength {
			handleError(w, apperrors.InvalidRequest(fmt.Sprintf("Keep the description under %d characters.", services.MaxDescriptionLength+1)))
			return
		}
	}

	if req.Category != models.TransactionCategoryPayment && req.Category != models.TransactionCategoryRepayment {
		if len(req.Splits) == 0 {
			handleError(w, apperrors.MissingRequiredField("Splits"))
			return
		}
	}

	expense := &models.Expense{
		ID:                req.ID,
		GroupID:           req.GroupID,
		TotalAmount:       req.TotalAmount,
		Currency:          req.Currency,
		Description:       req.Description,
		ReceiptImageURL:   h.ownReceipt(r, req.ReceiptImageURL),
		Type:              req.Type,
		Tax:               req.Tax,
		CGST:              req.CGST,
		SGST:              req.SGST,
		ServiceCharge:     req.ServiceCharge,
		Adjustments:       req.Adjustments,
		Payers:            req.Payers,
		PaidByUserID:      req.PaidByUserID,
		TabVersion:        req.TabVersion,
		KnowsSharedPlates: req.KnowsSharedPlates,
	}

	if req.Date != nil {
		expense.DateISO = *req.Date
		expense.Date = req.Date.Format("2006-01-02")
		expense.Time = req.Date.Format("15:04")
	}

	if len(req.ReceiptItems) > 0 {
		receiptItems := make([]models.ReceiptItem, 0, len(req.ReceiptItems))
		for _, item := range req.ReceiptItems {
			receiptItem := models.ReceiptItem{
				ID:    item.ID,
				Name:  item.Name,
				Price: item.Price,
			}
			for _, userID := range item.AssignedTo {
				receiptItem.Assignments = append(receiptItem.Assignments, models.ReceiptItemAssignment{
					UserID: userID,
				})
			}
			receiptItems = append(receiptItems, receiptItem)
		}
		expense.ReceiptItems = receiptItems
	}

	expense, err = h.expenseService.Create(r.Context(), userID, expense, req.Splits)
	if err != nil {
		handleError(w, err)
		return
	}

	zap.L().Info("Expense created",
		zap.String("expense_id", expense.ID),
		zap.String("group_id", expense.GroupID),
		zap.String("user_id", userID),
		zap.Float64("amount", expense.TotalAmount))

	respondJSON(w, http.StatusCreated, expense)
}

// readUpdate reads a changed version of an expense.
func (h *Handlers) readUpdate(r *http.Request) (*models.Expense, []models.ExpenseSplit, error) {
	var req UpdateExpenseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return nil, nil, apperrors.InvalidRequest("Invalid request body. Please provide valid JSON.")
	}

	// Pages opened before versions existed also split edited expenses wrongly, so they have to
	// be reloaded.
	if req.Version.IsZero() {
		return nil, nil, apperrors.PageOutdated()
	}

	if req.TotalAmount <= 0 {
		return nil, nil, apperrors.InvalidAmount("Total amount must be greater than zero.")
	}

	if req.Category != models.TransactionCategoryPayment && req.Category != models.TransactionCategoryRepayment {
		desc := strings.TrimSpace(req.Description)
		if desc == "" {
			return nil, nil, apperrors.MissingRequiredField("Description")
		}
		if utf8.RuneCountInString(desc) > services.MaxDescriptionLength {
			return nil, nil, apperrors.InvalidRequest(fmt.Sprintf("Keep the description under %d characters.", services.MaxDescriptionLength+1))
		}
	}

	if req.Category != models.TransactionCategoryPayment && req.Category != models.TransactionCategoryRepayment {
		if len(req.Splits) == 0 {
			return nil, nil, apperrors.MissingRequiredField("Splits")
		}
	}

	expense := &models.Expense{
		UpdatedAt:       req.Version,
		TotalAmount:     req.TotalAmount,
		Currency:        req.Currency,
		Description:     req.Description,
		ReceiptImageURL: h.ownReceipt(r, req.ReceiptImageURL),
		Type:            req.Type,
		Tax:             req.Tax,
		CGST:            req.CGST,
		SGST:            req.SGST,
		ServiceCharge:   req.ServiceCharge,
		Adjustments:     req.Adjustments,
		Payers:          req.Payers,
		PaidByUserID:    req.PaidByUserID,
	}

	if req.Date != nil {
		expense.DateISO = *req.Date
		expense.Date = req.Date.Format("2006-01-02")
		expense.Time = req.Date.Format("15:04")
	}

	if len(req.ReceiptItems) > 0 {
		receiptItems := make([]models.ReceiptItem, 0, len(req.ReceiptItems))
		for _, item := range req.ReceiptItems {
			receiptItem := models.ReceiptItem{
				ID:    item.ID,
				Name:  item.Name,
				Price: item.Price,
			}
			for _, userID := range item.AssignedTo {
				receiptItem.Assignments = append(receiptItem.Assignments, models.ReceiptItemAssignment{
					UserID: userID,
				})
			}
			receiptItems = append(receiptItems, receiptItem)
		}
		expense.ReceiptItems = receiptItems
	}

	return expense, req.Splits, nil
}

func (h *Handlers) UpdateExpense(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	expenseID := chi.URLParam(r, "expenseID")
	if _, err := uuid.Parse(expenseID); err != nil {
		handleError(w, apperrors.InvalidRequest("Invalid Expense ID format."))
		return
	}

	expense, splits, err := h.readUpdate(r)
	if err != nil {
		handleError(w, err)
		return
	}
	expense, err = h.expenseService.Update(r.Context(), expenseID, userID, expense, splits)
	if err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, expense)
}

// SetAsideExpense keeps a change in the history that someone made and then did not use.
func (h *Handlers) SetAsideExpense(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	expense, splits, err := h.readUpdate(r)
	if err != nil {
		handleError(w, err)
		return
	}
	respond(w, success, h.expenseService.SetAside(r.Context(), chi.URLParam(r, "expenseID"), userID, expense, splits))
}

func (h *Handlers) DeleteExpense(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}

	expenseID := chi.URLParam(r, "expenseID")
	if expenseID == "" {
		handleError(w, apperrors.MissingRequiredField("Expense ID"))
		return
	}

	if err := h.expenseService.Delete(r.Context(), expenseID, userID); err != nil {
		handleError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, map[string]string{"message": "Expense deleted successfully"})
}

const maxSearchResults = 50

// Search finds bills in all of the user's groups.
func (h *Handlers) Search(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	text := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(text) < 2 {
		respondJSON(w, http.StatusOK, []models.SearchResult{})
		return
	}
	results, err := h.expenseService.Search(r.Context(), userID, text, maxSearchResults)
	respond(w, results, err)
}

func (h *Handlers) GetExpenseHistory(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	history, err := h.expenseService.History(r.Context(), chi.URLParam(r, "expenseID"), userID)
	respond(w, history, err)
}

func (h *Handlers) GetGroupHistory(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	history, err := h.expenseService.GroupHistory(r.Context(), chi.URLParam(r, "groupID"), userID)
	respond(w, history, err)
}

func (h *Handlers) RestoreExpense(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	expense, err := h.expenseService.Restore(r.Context(), chi.URLParam(r, "expenseID"), userID)
	respond(w, expense, err)
}
