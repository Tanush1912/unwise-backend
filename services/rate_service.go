package services

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sync"
	"time"

	"unwise-backend/models"

	"go.uber.org/zap"
)

const ratesURL = "https://open.er-api.com/v6/latest/USD"

// RateService caches daily exchange rates. The provider's terms forbid passing the rates
// themselves on, so only converted amounts may leave the API.
type RateService struct {
	url   string
	mu    sync.Mutex
	rates map[string]float64
	next  time.Time
	err   error
}

func NewRateService() *RateService {
	return &RateService{url: ratesURL}
}

func (s *RateService) latest(ctx context.Context) (map[string]float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().Before(s.next) {
		return s.rates, s.err
	}
	// Not tied to the request: one person leaving the page should not fail it for everyone.
	if err := s.fetch(context.WithoutCancel(ctx)); err != nil {
		if s.rates == nil {
			s.err, s.next = err, time.Now().Add(30*time.Second)
			return nil, err
		}
		// Yesterday's rates are close enough for an estimate. Wait before asking again.
		zap.L().Warn("Using old exchange rates", zap.Error(err))
		s.next = time.Now().Add(time.Hour)
	}
	return s.rates, nil
}

func (s *RateService) fetch(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("fetching exchange rates: %w", err)
	}
	defer resp.Body.Close()

	var body struct {
		Result string             `json:"result"`
		Rates  map[string]float64 `json:"rates"`
		Next   int64              `json:"time_next_update_unix"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return fmt.Errorf("reading exchange rates: %w", err)
	}
	if resp.StatusCode != http.StatusOK || body.Result != "success" {
		return fmt.Errorf("exchange rates unavailable: status %d, result %q", resp.StatusCode, body.Result)
	}
	s.err = nil
	s.rates, s.next = body.Rates, time.Unix(body.Next, 0)
	// Never ask more than hourly, even if the provider's update time is already past.
	if soonest := time.Now().Add(time.Hour); s.next.Before(soonest) {
		s.next = soonest
	}
	return nil
}

// Converter returns a function that turns amounts into the given currency at today's rates.
func (s *RateService) Converter(ctx context.Context, currency string) (func(amount float64, from string) (float64, error), error) {
	rates, err := s.latest(ctx)
	if err != nil {
		return nil, err
	}
	return func(amount float64, from string) (float64, error) {
		if rates[from] == 0 || rates[currency] == 0 {
			return 0, fmt.Errorf("no exchange rate from %s to %s", from, currency)
		}
		return amount / rates[from] * rates[currency], nil
	}, nil
}

// Simplify combines everything two people owe each other into one estimated debt in the
// given currency. Parts keeps the exact debts, which are what actually gets settled.
func (s *RateService) Simplify(ctx context.Context, debts []models.DebtEdge, currency string) ([]models.DebtEdge, error) {
	rates, err := s.latest(ctx)
	if err != nil {
		return nil, err
	}

	combined := []models.DebtEdge{}
	pairs := make(map[[2]string]int)
	for _, debt := range debts {
		from, to := rates[debt.Currency], rates[currency]
		if from == 0 || to == 0 {
			return nil, fmt.Errorf("no exchange rate from %s to %s", debt.Currency, currency)
		}
		amount := debt.Amount / from * to

		i, ok := pairs[[2]string{debt.FromUser.ID, debt.ToUser.ID}]
		if !ok {
			if i, ok = pairs[[2]string{debt.ToUser.ID, debt.FromUser.ID}]; ok {
				amount = -amount
			} else {
				i = len(combined)
				pairs[[2]string{debt.FromUser.ID, debt.ToUser.ID}] = i
				combined = append(combined, models.DebtEdge{FromUser: debt.FromUser, ToUser: debt.ToUser, Currency: currency})
			}
		}
		combined[i].Amount += amount
		combined[i].Parts = append(combined[i].Parts, models.Settlement{
			FromUserID: debt.FromUser.ID, ToUserID: debt.ToUser.ID, Amount: debt.Amount, Currency: debt.Currency,
		})
	}

	for i := range combined {
		debt := &combined[i]
		if debt.Amount < 0 {
			debt.FromUser, debt.ToUser, debt.Amount = debt.ToUser, debt.FromUser, -debt.Amount
		}
		if len(debt.Parts) == 1 && debt.Parts[0].Currency == currency {
			debt.Amount = debt.Parts[0].Amount
			continue
		}
		factor := RoundingFactor
		if wholeUnitCurrencies[currency] {
			factor = 1
		}
		debt.Amount = math.Round(debt.Amount*factor) / factor
	}
	return combined, nil
}
