package services

import (
	"context"
	"slices"
	"strings"

	"unwise-backend/database"
	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"
)

// couples are pairs of members who settle together. Their bills and balances stay their own: one of
// them stands for both only where it is worked out who pays whom. Separating a couple therefore
// brings back exactly what there was, plus what they did for each other in the meantime.
type couples [][]string

func (c couples) partnerOf(userID string) string {
	for _, pair := range c {
		if i := slices.Index(pair, userID); i >= 0 {
			return pair[1-i]
		}
	}
	return ""
}

// standIn is the one of a couple who appears in debts: the viewer if possible, or always the same one.
func (c couples) standIn(userID, viewerID string) string {
	partner := c.partnerOf(userID)
	if partner == "" || userID == viewerID {
		return userID
	}
	if partner == viewerID {
		return partner
	}
	return min(userID, partner)
}

func coupleName(a, b string) string {
	first := func(name string) string { name, _, _ = strings.Cut(name, " "); return name }
	return first(a) + " & " + first(b)
}

// combine adds up the balances (user, then currency) of every couple.
func (c couples) combine(balances map[string]map[string]float64, viewerID string) map[string]map[string]float64 {
	if len(c) == 0 {
		return balances
	}
	combined := make(map[string]map[string]float64)
	for userID, currencies := range balances {
		id := c.standIn(userID, viewerID)
		if combined[id] == nil {
			combined[id] = make(map[string]float64)
		}
		for currency, amount := range currencies {
			combined[id][currency] += amount
		}
	}
	return combined
}

// together adds up the balances of every couple in one currency.
func (c couples) together(balances map[string]float64, viewerID string) map[string]float64 {
	combined := make(map[string]float64)
	for userID, amount := range balances {
		combined[c.standIn(userID, viewerID)] += amount
	}
	return combined
}

// loadCouples leaves out pairs that became one person when someone joined as their partner's guest.
func loadCouples(ctx context.Context, groupRepo repository.GroupRepository, groupID string) (couples, error) {
	pairs, err := groupRepo.GetCouples(ctx, []string{groupID})
	if err != nil {
		return nil, apperrors.DatabaseError("getting couples", err)
	}
	return pairs[groupID], nil
}

// SetCouple makes two members settle together, or separates them again.
func (s *groupService) SetCouple(ctx context.Context, groupID, userID, a, b string, isTogether bool) error {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return err
	}
	return s.db.WithTx(ctx, func(q database.Querier) error {
		groupRepo := s.groupRepo.WithTx(q)
		if err := groupRepo.Lock(ctx, groupID); err != nil {
			return apperrors.DatabaseError("locking group", err)
		}
		existing, err := loadCouples(ctx, groupRepo, groupID)
		if err != nil {
			return err
		}
		kept := slices.DeleteFunc(slices.Clone(existing), func(pair []string) bool { return slices.Contains(pair, a) && slices.Contains(pair, b) })
		if isTogether {
			members, err := groupRepo.GetMembers(ctx, groupID)
			if err != nil {
				return apperrors.DatabaseError("getting members", err)
			}
			isHere := func(id string) bool {
				return slices.ContainsFunc(members, func(m models.User) bool { return m.ID == id })
			}
			if a == b || !isHere(a) || !isHere(b) {
				return apperrors.InvalidRequest("Pick two people from the group.")
			}
			if kept.partnerOf(a) != "" || kept.partnerOf(b) != "" {
				return apperrors.InvalidRequest("One of them settles with someone else already.")
			}
			kept = append(kept, []string{min(a, b), max(a, b)})
		}
		if err := groupRepo.SetCouples(ctx, groupID, kept); err != nil {
			return apperrors.DatabaseError("saving couples", err)
		}
		return nil
	})
}
