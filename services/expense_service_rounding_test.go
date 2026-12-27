package services

import (
	"testing"

	"unwise-backend/models"
)

func TestRoundToCentsKeepsTheTotal(t *testing.T) {
	expense := &models.Expense{TotalAmount: 99.99, Payers: []models.ExpensePayer{{AmountPaid: 99.99}}}
	halves := []models.ExpenseSplit{{Amount: 49.995}, {Amount: 49.995}}
	roundToCents(expense, halves)
	if halves[0].Amount != 50 || halves[1].Amount != 49.99 || expense.Payers[0].AmountPaid != 99.99 {
		t.Errorf("halves of 99.99 = %v, payer %v", halves, expense.Payers[0].AmountPaid)
	}

	expense = &models.Expense{TotalAmount: 1}
	thirds := []models.ExpenseSplit{{Amount: 0.3333}, {Amount: 0.3333}, {Amount: 0}, {Amount: 0.3334}}
	roundToCents(expense, thirds)
	if thirds[0].Amount != 0.33 || thirds[1].Amount != 0.33 || thirds[2].Amount != 0 || thirds[3].Amount != 0.34 {
		t.Errorf("thirds of 1 = %v", thirds)
	}

	cent := []models.ExpenseSplit{{Amount: 0.005}, {Amount: 0.005}}
	roundToCents(&models.Expense{TotalAmount: 0.01}, cent)
	if cent[0].Amount != 0.01 || cent[1].Amount != 0 {
		t.Errorf("halves of 0.01 = %v", cent)
	}
}
