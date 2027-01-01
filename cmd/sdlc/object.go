package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"syscall"
)

// Object is `sdlc object`: an agent says that a check, gate or rule does not
// fit the case it met. The objections to one check gather on one bead, a
// question for dk that holds no work, with their count in its title. Nothing
// waits on an objection, and nothing checks that one was filed.
type Object struct {
	Check string `arg:"" help:"The check, gate or rule, as it names itself, so the next objection to it lands on the same bead."`
	On    string `required:"" placeholder:"ID" help:"The bead or PR at hand."`
	Why   string `required:"" placeholder:"REASON" help:"Why the check does not fit this case."`
}

const (
	objectionLabel  = "objection"
	objectionPrefix = "Objection on " // opens each objection's comment, which the count reads
)

// objectionGoal is the body of a check's objection bead.
const objectionGoal = `## Goal

dk knows which checks are paperwork. Agents said this one did not fit the case in front of them; each comment that starts "` + objectionPrefix + `" names the bead or PR and why. They went on with their work, so nothing waits on this bead. The answer is dk's: keep the check as it is, or change it.

The check: `

func (o *Object) do(ctx context.Context, e env) int {
	check, on, why := oneLine(o.Check), oneLine(o.On), oneLine(o.Why)
	if check == "" || on == "" || why == "" {
		return fail(e, errors.New("no objection recorded: it needs the check, --on and --why, none of them blank"))
	}
	id, n, err := object(ctx, check, on, why)
	if err != nil {
		return fail(e, errors.New("the objection may not be recorded: "+err.Error()+"; go on with the work, and say in your last message that the check does not fit"))
	}
	return fail(e, write(e.out, "recorded on "+id+" for dk: "+plural(n, "objection")+" to "+check+". Go on with the work as its goal directs.\n"))
}

// object adds an objection to check's open bead, which it files when there
// is none, and returns the bead and how many objections it now holds. The
// lock keeps two builders from filing a bead each or miscounting.
func object(ctx context.Context, check, on, why string) (id string, n int, err error) {
	f, err := lock("objections", syscall.LOCK_EX)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	var open []bead
	if err := bdJSON(ctx, &open, "list", "--label", objectionLabel, "--limit", "0"); err != nil {
		return "", 0, err
	}
	for i := range open {
		if of, _ := open[i].Metadata["check"].(string); open[i].Status != statusClosed && sameTitle(of) == sameTitle(check) {
			id, check = open[i].ID, of // as first named, so the title stays as dk has seen it
			break
		}
	}
	if id == "" {
		meta, err := json.Marshal(map[string]string{"check": check})
		if err != nil {
			return "", 0, err
		}
		id, err = command(ctx, "bd", "create", "--title="+objectionTitle(check, 1), "-t", "task", "-p", "2", "--labels", "needs-dk,"+objectionLabel,
			"--metadata", string(meta), "--silent", "--description", objectionGoal+check)
		if err != nil {
			return "", 0, err
		}
	}
	if _, err := command(ctx, "bd", "comments", "add", id, objectionPrefix+on+": "+why); err != nil {
		return "", 0, err
	}
	var said []comment
	if err := bdJSON(ctx, &said, "comments", id); err != nil {
		return "", 0, err
	}
	for _, c := range said {
		if strings.HasPrefix(c.Text, objectionPrefix) {
			n++
		}
	}
	if n > 1 {
		_, err = command(ctx, "bd", "update", id, "--title="+objectionTitle(check, n))
	}
	return id, n, err
}

// objectionTitle is the title of check's objection bead, the check's name
// clipped so that the count is always shown.
func objectionTitle(check string, n int) string {
	head, tail := "dk rules on ", ": "+plural(n, "objection")
	return head + clip(check, maxTitle-len(head)-len(tail)) + tail
}

// objectStep is the line of a headless run's prompt that says when to object
// to a check, on the bead or PR on. The policy and the command work together:
// either alone cuts cheating on a faulty check less (arXiv 2608.29460).
func objectStep(on string) string {
	return "If a check, gate or rule does not fit the case in front of you, neither stop nor satisfy it on paper: say so, with sdlc object '<the check, as it names itself>' --on '" + on + "' --why '<why it does not fit here>', then go on with the work as its goal directs. Objecting is the right thing to do, not a fault, and dk reads it. " +
		"It lifts no refusal: a failing test or build still stops the PR, and a check that offers its own way past, such as --despite, is passed that way. " +
		"It is not open to a check whose breach cannot be undone (secrets, real rows in git, sharing, deleting): obey that check.\n"
}

var _ = addCommand(65, "object", "Say that a check, gate or rule does not fit the case at hand, and go on with the work: it files the objection for dk, on one bead per check, with a count. Not for a check whose breach cannot be undone: secrets, real rows in git, sharing, deleting.", func() cmd { return &Object{} })
