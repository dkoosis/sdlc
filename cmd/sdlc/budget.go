package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// actionsBudget is what the organization that owns this repo has spent on
// GitHub Actions this month, in UTC as GitHub bills, and the budget at which
// GitHub refuses its jobs, 0 when there is no such budget, as in a person's
// repo, whose budget GitHub shows to no one and so is not read. It is an error
// when GitHub does not show an organization's: the token is not an org admin's. The budget list documents a consumed_amount but a real org's
// has none, so the spend is the usage report's, net of included minutes.
func actionsBudget(ctx context.Context) (spent, limit float64, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if personsRepo(ctx) {
		return 0, 0, nil
	}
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
		return 0, 0, nil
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

// personsRepo reports whether GitHub says a person owns this repo. It is false
// when GitHub does not answer, so the budget read then says why it failed.
func personsRepo(ctx context.Context) bool {
	kind, err := command(ctx, "gh", "api", "users/{owner}", "--jq", ".type") // gh fills in the repo's owner
	return err == nil && strings.TrimSpace(kind) == "User"
}

// budgetNear is the share of the Actions budget at which a starting sweep
// says so: early enough to raise the budget before GitHub refuses CI (sdlc-6phd).
const budgetNear = 0.8

// budgetLine is what a starting sweep says of the Actions budget: the spend
// and the budget once budgetNear of it is spent, why when it was not read
// within 2*sourceWait, and "" with less spent or no hard-stop budget.
func budgetLine(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 2*sourceWait)
	defer cancel()
	spent, limit, err := actionsBudget(ctx)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) && err != nil:
		return fmt.Sprintf("GitHub Actions budget not read: GitHub did not answer in %s\n", 2*sourceWait)
	case err != nil:
		return "GitHub Actions budget not read (GitHub shows it only to an organization's admin, never for a person's repo): " + oneLine(err.Error()) + "\n"
	case limit <= 0 || spent < budgetNear*limit-0.005: // as actionsSpent
		return ""
	}
	return fmt.Sprintf("GitHub Actions budget: $%.2f of the organization's $%.2f is spent this month; GitHub refuses CI once all of it is\n", spent, limit)
}

// actionsSpent says why no bead may start: the organization's hard-stop
// Actions budget is spent, so GitHub refuses each bead's CI. budgetLine
// warns before that, so no share is held back. It is "" when one
// may. When the budget cannot be read it is last, what the sweep's read
// before this one said: one 502 does not refill a budget.
func actionsSpent(ctx context.Context, last string) string {
	spent, limit, err := actionsBudget(ctx)
	if err != nil {
		return last
	}
	if limit <= 0 || spent < limit-0.005 { // a limit of 0 is no budget; half a cent covers the sum's rounding
		return ""
	}
	return fmt.Sprintf("$%.2f spent of the organization's $%.2f GitHub Actions budget this month: GitHub refuses its jobs until the budget is raised or the month ends", spent, limit)
}

// actionsJob is the job id in an Actions check's details URL, which is also
// the id of its check run.
var actionsJob = regexp.MustCompile(`/actions/runs/\d+/job/(\d+)`)

// jobsRefused says why no builder can fix p's failing CI: GitHub started none
// of its failed jobs, as over a failed payment, and gives the reason only in
// each job's annotations. It is "" when any failed check is not such a job, or
// its annotations cannot be read.
func jobsRefused(ctx context.Context, p pr) (why string) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for _, c := range p.Checks {
		if !p.counts(c) || !failed(c) {
			continue
		}
		m := actionsJob.FindStringSubmatch(c.DetailsURL)
		if m == nil {
			return ""
		}
		var notes []struct{ Message string }
		if err := ghJSON(ctx, &notes, "api", "repos/{owner}/{repo}/check-runs/"+m[1]+"/annotations"); err != nil || len(notes) == 0 {
			return ""
		}
		for _, n := range notes { // a job that ran may print these words, but it has its exit's annotation too
			said, ok := strings.CutPrefix(n.Message, "The job was not started because ")
			if !ok {
				return ""
			}
			why, _, _ = strings.Cut(said, ". ")
		}
	}
	if why == "" {
		return ""
	}
	return "GitHub did not start its jobs: " + strings.TrimSuffix(why, ".") + ". Rerun the failed jobs once that is settled"
}
