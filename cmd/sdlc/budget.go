package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// actionsBudget is what the organization that owns this repo has spent on
// GitHub Actions this month, in UTC as GitHub bills, and the budget at which
// GitHub refuses its jobs. It is an error when there is no such budget or
// GitHub does not show it: the owner is a person, or the token is not an
// org admin's. The budget list documents a consumed_amount but a real org's
// has none, so the spend is the usage report's, net of included minutes.
func actionsBudget(ctx context.Context) (spent, limit float64, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	const billing = "orgs/{owner}/settings/billing/" // gh fills in the repo's owner
	var set struct {
		Budgets []struct {
			SKU    string  `json:"budget_product_sku"`
			Scope  string  `json:"budget_scope"`
			Amount float64 `json:"budget_amount"`
			Hard   bool    `json:"prevent_further_usage"`
		}
	}
	if err := ghJSON(ctx, &set, "api", billing+"budgets?per_page=100"); err != nil {
		return 0, 0, err
	}
	for _, b := range set.Budgets {
		if b.Hard && b.Scope == "organization" && strings.EqualFold(b.SKU, "actions") {
			limit = b.Amount
		}
	}
	if limit <= 0 { // of a $0 budget no share is left to measure
		return 0, 0, errors.New("no hard-stop Actions budget")
	}
	var used struct {
		UsageItems []struct {
			Product   string
			NetAmount float64
		}
	}
	now := time.Now().UTC()
	if err := ghJSON(ctx, &used, "api", fmt.Sprintf("%susage?year=%d&month=%d", billing, now.Year(), now.Month())); err != nil {
		return 0, 0, err
	}
	for _, u := range used.UsageItems {
		if strings.EqualFold(u.Product, "actions") {
			spent += u.NetAmount
		}
	}
	return spent, limit, nil
}

// actionsNearlySpent says why no bead may start: under 20% of the
// organization's hard-stop Actions budget is left, and each bead's CI spends
// it. It is "" when one may. When the budget cannot be read it is last, what
// the sweep's read before this one said: one 502 does not refill a budget.
func actionsNearlySpent(ctx context.Context, last string) string {
	spent, limit, err := actionsBudget(ctx)
	if err != nil {
		return last
	}
	if spent*5 <= limit*4 {
		return ""
	}
	return fmt.Sprintf("$%.2f spent of the organization's $%.2f GitHub Actions budget this month: under 20%% is left, and GitHub refuses its jobs once it is gone", spent, limit)
}
