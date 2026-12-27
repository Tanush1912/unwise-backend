package services

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
)

func TestCouplesOnlyChangeWhoPaysWhom(t *testing.T) {
	for range 5000 {
		n := 3 + rand.Intn(6)
		balances, sum := map[string]map[string]float64{}, 0
		for i := range n {
			cents := rand.Intn(200001) - 100000
			if i == n-1 {
				cents = -sum
			}
			sum += cents
			balances[fmt.Sprintf("p%d", i)] = map[string]float64{"INR": float64(cents) / 100}
		}
		pairs := couples{{"p0", "p1"}}
		if n > 4 {
			pairs = append(pairs, []string{"p2", "p3"})
		}
		viewer := fmt.Sprintf("p%d", rand.Intn(n))
		debts := settlementsFor(pairs.combine(balances, viewer))

		after := map[string]float64{}
		for id, b := range balances {
			after[pairs.standIn(id, viewer)] += b["INR"]
		}
		for _, d := range debts {
			if pairs.standIn(d.FromUserID, viewer) == pairs.standIn(d.ToUserID, viewer) || pairs.partnerOf(viewer) == d.FromUserID || pairs.partnerOf(viewer) == d.ToUserID {
				t.Fatalf("debt within a couple, or not in the viewer's name: %+v", d)
			}
			after[d.FromUserID] += d.Amount
			after[d.ToUserID] -= d.Amount
		}
		for id, left := range after {
			if math.Abs(left) > BalanceThreshold {
				t.Fatalf("%s still has %v after everyone paid", id, left)
			}
		}
		if len(debts) > n-len(pairs)-1 {
			t.Fatalf("%d payments for %d people and %d couples", len(debts), n, len(pairs))
		}
	}
}
