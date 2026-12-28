package services

import (
	"context"
	"errors"
	"time"
	// The server's image has no list of time zones.
	_ "time/tzdata"

	"unwise-backend/database"
	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	maxRecurringBills = 30
	// maxMissedBills is how many are added at once when nobody opened the group for a long time.
	maxMissedBills = 12
	// billHour is when a repeated bill says it was paid.
	billHour = 9
	// addDueWithin is how long a page waits for this. What is left is added the next time.
	addDueWithin = 2 * time.Second
)

type RecurringService struct {
	recurringRepo *repository.RecurringRepository
	expenseRepo   repository.ExpenseRepository
	groupRepo     repository.GroupRepository
	expenses      *expenseService
	db            *database.DB
}

func NewRecurringService(recurringRepo *repository.RecurringRepository, expenseRepo repository.ExpenseRepository, groupRepo repository.GroupRepository, db *database.DB) *RecurringService {
	return &RecurringService{recurringRepo, expenseRepo, groupRepo, &expenseService{expenseRepo: expenseRepo, groupRepo: groupRepo, db: db}, db}
}

// occurrence returns the date of the nth bill. A month without a 31st uses its last day.
func occurrence(start time.Time, every string, n int) time.Time {
	switch every {
	case "week":
		return start.AddDate(0, 0, 7*n)
	case "year":
		n *= 12
	}
	first := time.Date(start.Year(), start.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(start.Day(), last)-1)
}

// nextAfter returns the first date of the series that is later than the given one.
func nextAfter(start time.Time, every string, date time.Time) time.Time {
	for n := 1; ; n++ {
		if next := occurrence(start, every, n); next.After(date) {
			return next
		}
	}
}

// today is the date in a time zone, as midnight UTC like the dates in the database.
func today(now time.Time, timeZone string) (time.Time, error) {
	location, err := time.LoadLocation(timeZone)
	if err != nil {
		return time.Time{}, err
	}
	y, m, d := now.In(location).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), nil
}

// AddDue adds the bills whose day has come, in one group or in all groups of a user. It runs when
// someone looks, so there is nothing that has to run in the background. It never fails a request:
// whatever goes wrong is tried again the next time.
func (s *RecurringService) AddDue(ctx context.Context, groupID, userID string) {
	ctx, cancel := context.WithTimeout(ctx, addDueWithin)
	defer cancel()
	now := time.Now()
	// The date is ahead of UTC by up to 14 hours in some places.
	due, err := s.recurringRepo.Due(ctx, groupID, userID, now.UTC().Add(14*time.Hour))
	if err != nil {
		zap.L().Error("Could not look for due bills", zap.Error(err))
		return
	}
	for _, bill := range due {
		date, err := today(now, bill.TimeZone)
		if err != nil {
			zap.L().Error("Unknown time zone of a recurring bill", zap.String("id", bill.ID), zap.Error(err))
			continue
		}
		if bill.NextOn.After(date) {
			continue
		}
		for range maxMissedBills {
			isAdded, err := s.addNext(ctx, bill.GroupID, bill.ID, date)
			var problem *apperrors.AppError
			if errors.As(err, &problem) && problem.Type == apperrors.ErrorTypeBadRequest {
				// Someone on this bill has left, so nobody knows who should pay now.
				err = s.recurringRepo.SetProblem(ctx, bill.ID, "Someone on this bill has left the group.")
			}
			if apperrors.IsCheckViolation(err) {
				err = s.recurringRepo.SetProblem(ctx, bill.ID, "The shares on this bill do not add up.")
			}
			if err != nil {
				zap.L().Error("Could not add a recurring bill", zap.String("id", bill.ID), zap.Error(err))
			}
			if err != nil || !isAdded {
				break
			}
		}
	}
}

// addNext adds the next bill and moves on, both or neither. Others wait at the lock, and then see
// that it is done.
func (s *RecurringService) addNext(ctx context.Context, groupID, id string, today time.Time) (isAdded bool, err error) {
	err = s.db.WithTx(ctx, func(q database.Querier) error {
		// The group first, like everything else that locks both.
		if err := s.groupRepo.WithTx(q).Lock(ctx, groupID); err != nil {
			return apperrors.DatabaseError("locking group", err)
		}
		bill, err := s.recurringRepo.Lock(ctx, q, id)
		if err != nil {
			return apperrors.DatabaseError("locking recurring bill", err)
		}
		if bill == nil || bill.Problem != "" || bill.NextOn.After(today) {
			return nil
		}
		location, err := time.LoadLocation(bill.TimeZone)
		if err != nil {
			return err
		}
		version := withoutRepeats(bill.Bill)
		version.DateISO = time.Date(bill.NextOn.Year(), bill.NextOn.Month(), bill.NextOn.Day(), billHour, 0, 0, 0, location)
		version.Date, version.Time = version.DateISO.Format(time.DateOnly), version.DateISO.Format("15:04")
		version.RecurringID, version.ReceiptImageURL = &bill.ID, nil
		expense, splits := version.Expense(uuid.NewString(), bill.GroupID)
		if err := s.expenses.insert(ctx, q, bill.UserID, expense, splits, "added", nil); err != nil {
			return err
		}
		if err := s.recurringRepo.SetNext(ctx, q, id, nextAfter(bill.StartOn, bill.Every, bill.NextOn)); err != nil {
			return apperrors.DatabaseError("moving recurring bill on", err)
		}
		isAdded = true
		return nil
	})
	return isAdded, err
}

func (s *RecurringService) billFor(ctx context.Context, expenseID, userID string) (*models.Expense, error) {
	expense, err := s.expenseRepo.GetByID(ctx, expenseID)
	if apperrors.IsNotFoundError(err) {
		return nil, apperrors.ExpenseNotFound()
	} else if err != nil {
		return nil, apperrors.DatabaseError("getting expense", err)
	}
	return expense, RequireGroupMembership(ctx, s.groupRepo, expense.GroupID, userID)
}

// Repeat adds the same bill again every week, month or year.
func (s *RecurringService) Repeat(ctx context.Context, expenseID, userID, every, timeZone string) error {
	expense, err := s.billFor(ctx, expenseID, userID)
	if err != nil {
		return err
	}
	if every != "week" && every != "month" && every != "year" || expense.Category != models.TransactionCategoryExpense {
		return apperrors.InvalidRequest("This cannot repeat.")
	}
	if expense.RecurringID != nil {
		// Asked again after the first answer got lost. The bill can have been corrected in between.
		if same, err := s.recurringRepo.ByID(ctx, *expense.RecurringID); err != nil {
			return apperrors.DatabaseError("getting recurring bill", err)
		} else if same != nil && same.Every == every {
			// The next ones can have been changed from a later bill since.
			if isLatest, err := s.recurringRepo.IsLatest(ctx, same.ID, expenseID); err != nil {
				return apperrors.DatabaseError("getting recurring bill", err)
			} else if !isLatest {
				return nil
			}
			return s.Change(ctx, same.ID, userID, expenseID)
		}
	}
	date, err := today(time.Now(), timeZone)
	if err != nil || timeZone == "" {
		return apperrors.InvalidRequest("Unknown time zone.")
	}
	if err := s.expenses.validateExpenseAmounts(expense, expense.Splits); err != nil {
		return err
	}
	start, err := time.Parse(time.DateOnly, expense.Date)
	if err != nil {
		return apperrors.InternalError(err)
	}
	existing, err := s.recurringRepo.ByGroup(ctx, expense.GroupID)
	if err != nil {
		return apperrors.DatabaseError("getting recurring bills", err)
	}
	if len(existing) >= maxRecurringBills {
		return apperrors.InvalidRequest("This group has a lot of repeating bills. Stop one first.")
	}
	// Repeating an old bill starts now, and does not add everything since then.
	next := nextAfter(start, every, start)
	if !next.After(date) {
		next = nextAfter(start, every, date)
	}
	isAdded, err := s.recurringRepo.Add(ctx, models.RecurringBill{
		ID: uuid.NewString(), GroupID: expense.GroupID, UserID: userID, Every: every, StartOn: start, NextOn: next, TimeZone: timeZone, Bill: versionOf(expense, expense.Splits),
	}, expenseID)
	if err != nil {
		return apperrors.DatabaseError("adding recurring bill", err)
	}
	if !isAdded {
		return apperrors.InvalidRequest("This bill repeats already.")
	}
	return nil
}

func (s *RecurringService) List(ctx context.Context, groupID, userID string) ([]models.RecurringBill, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return nil, err
	}
	bills, err := s.recurringRepo.ByGroup(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting recurring bills", err)
	}
	return bills, nil
}

func (s *RecurringService) find(ctx context.Context, id, userID string) (*models.RecurringBill, error) {
	bill, err := s.recurringRepo.ByID(ctx, id)
	if err != nil {
		return nil, apperrors.DatabaseError("getting recurring bill", err)
	}
	if bill == nil {
		return nil, apperrors.InvalidRequest("This bill does not repeat any more.")
	}
	return bill, RequireGroupMembership(ctx, s.groupRepo, bill.GroupID, userID)
}

// Change makes the next bills look like this one.
func (s *RecurringService) Change(ctx context.Context, id, userID, expenseID string) error {
	bill, err := s.find(ctx, id, userID)
	if err != nil {
		return err
	}
	expense, err := s.billFor(ctx, expenseID, userID)
	if err != nil {
		return err
	}
	if expense.GroupID != bill.GroupID {
		return apperrors.InvalidRequest("This bill is in another group.")
	}
	if err := s.expenses.validateExpenseAmounts(expense, expense.Splits); err != nil {
		return err
	}
	next := bill.NextOn
	if bill.Problem != "" {
		// What was missed in the meantime was for the group to sort out by hand.
		date, err := today(time.Now(), bill.TimeZone)
		if err != nil {
			return apperrors.InternalError(err)
		}
		if next.Before(date) {
			next = nextAfter(bill.StartOn, bill.Every, date.AddDate(0, 0, -1))
		}
	}
	if err := s.recurringRepo.SetBill(ctx, id, versionOf(expense, expense.Splits), next); err != nil {
		return apperrors.DatabaseError("changing recurring bill", err)
	}
	return nil
}

func (s *RecurringService) Stop(ctx context.Context, id, userID string) error {
	if _, err := s.find(ctx, id, userID); err != nil {
		return err
	}
	if err := s.recurringRepo.Delete(ctx, id); err != nil {
		return apperrors.DatabaseError("stopping recurring bill", err)
	}
	return nil
}
