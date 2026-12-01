// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Every actions/checkout step declares persist-credentials: false
// (task THE-CHECKOUT-KEEPS-NO-CREDENTIAL).
//
// By default the action writes the job's token into the runner's .git/config, and no step in this tree
// reads it: no workflow runs git push, fetch, pull or remote, and none declares a submodule. The one
// place that needs a token to write outward passes it explicitly, as GH_TOKEN for gh release create
// and as password: for docker/login-action. So the credential the checkout leaves behind is a
// capability nobody uses, and in release.yml's binaries job it sits beside contents: write, where any
// later step of that job, a third-party action among them, finds a credential able to push to this
// repository.
//
// Two decisions, each with its own reason.
//
//  1. The assertion is on the value and never on the presence of the key. A check that looked for the
//     key would pass a `persist-credentials: true`, which is the default written out loud rather than
//     the default removed, and the green would then say the opposite of what happened.
//  2. The guard has its own name and is not a second arm of action-pin-guard. The name is what a
//     reader sees in the red, and an action-pin-guard failing over a credential sends them to
//     investigate the wrong question. Only the parse is shared, through readWorkflowDocs.
//
// What it judges is the action this tree uses, actions/checkout, by that exact path. A fork of it, or
// another action with the same behaviour, escapes the sweep: matching anything ending in /checkout
// would accuse an unrelated action with that name, and the honest form of a total rule is to name the
// action the contract names. Adopting a fork would be a decision, and it would come with this guard
// learning the new name.
const checkoutAction = "actions/checkout"

// checkoutCredentialKey is the input that turns the default off. Its value has to read as false, which
// is the one spelling the contract admits; anything else is reported with what was found, because a
// guard that silently accepted a near-miss would be measuring presence again.
// the value it is compared against is false.
//
//nolint:gosec // G101 reads the name of the input as a credential; it is the name of a key, and
const checkoutCredentialKey = "persist-credentials"

// checkoutStep is one actions/checkout step, with where its uses: line was written and what the step
// declares about the credential.
type checkoutStep struct {
	file     string
	line     int
	declared bool
	value    string
}

// cmdCheckoutCredentialCheck parses the checkout-credential-check subcommand's flags and runs it.
func cmdCheckoutCredentialCheck(args []string) int {
	fs := flag.NewFlagSet("checkout-credential-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	workflows := fs.String("workflows", workflowsDir, "directory holding the CI workflow files")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runCheckoutCredentialCheck(*workflows, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "checkout-credential-check: %v\n", err)
		return 1
	}
	return 0
}

// runCheckoutCredentialCheck fails when an actions/checkout step does not declare
// persist-credentials: false, and when no workflow file was read at all.
//
// The count prints in both colours, for the reason action-pin-check prints its table: what a reader
// wants from a green run is how many checkout steps were measured, and a green with no number in it is
// a claim rather than a report.
func runCheckoutCredentialCheck(workflows string, out io.Writer) error {
	docs, err := readWorkflowDocs(workflows)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		return fmt.Errorf("read no workflow file under %s, so nothing was checked: a sweep over no "+
			"input cannot report that no checkout keeps a credential. Point -workflows at the "+
			"directory that holds them", workflows)
	}

	var steps []checkoutStep
	for _, d := range docs {
		steps = append(steps, collectCheckoutSteps(d.file, d.doc)...)
	}

	var missing, wrong []string
	for _, s := range steps {
		switch {
		case !s.declared:
			missing = append(missing, fmt.Sprintf("%s:%d: uses: %s", s.file, s.line, checkoutAction))
		case !strings.EqualFold(s.value, "false"):
			wrong = append(wrong, fmt.Sprintf("%s:%d: %s: %s", s.file, s.line, checkoutCredentialKey, s.value))
		}
	}

	_, _ = fmt.Fprintf(out, "checkout-credential-check: %d %s step(s) in %d workflow file(s) under %s, "+
		"%d of them declaring %s: false.\n", len(steps), checkoutAction, len(docs), workflows,
		len(steps)-len(missing)-len(wrong), checkoutCredentialKey)

	if len(missing) == 0 && len(wrong) == 0 {
		return nil
	}
	var b strings.Builder
	if len(missing) > 0 {
		b.WriteString("a checkout step does not declare " + checkoutCredentialKey + ": false, so it " +
			"leaves the job token in the runner's .git/config:\n")
		for _, site := range missing {
			b.WriteString("  " + site + "\n")
		}
	}
	if len(wrong) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("a checkout step declares " + checkoutCredentialKey + " with something other " +
			"than false, which writes the default out loud rather than removing it:\n")
		for _, site := range wrong {
			b.WriteString("  " + site + "\n")
		}
	}
	b.WriteString("  the day a job has to push by git this guard fails, and that is the point: " +
		"giving a job back a credential is a decision to write down, not a guard to switch off.\n")
	return errors.New(strings.TrimRight(b.String(), "\n"))
}

// collectCheckoutSteps walks every node of one parsed workflow and returns each mapping that runs
// actions/checkout, together with what its own with: block says about the credential.
//
// It walks the whole tree rather than jobs[].steps[] for the reason collectUses does: a fixed path
// reintroduces the list-of-places problem one level down, and a step written somewhere this function
// does not know about is still a step that checks out the repository. The with: block is read from the
// same mapping as the uses: key, never from an ancestor, because that is where the action's inputs live
// and a with: further up belongs to something else.
func collectCheckoutSteps(file string, node *yaml.Node) []checkoutStep {
	var out []checkoutStep
	if node.Kind == yaml.MappingNode {
		if step, ok := checkoutStepOf(file, node); ok {
			out = append(out, step)
		}
	}
	for _, child := range node.Content {
		out = append(out, collectCheckoutSteps(file, child)...)
	}
	return out
}

// checkoutStepOf reads one mapping and reports whether it runs actions/checkout.
func checkoutStepOf(file string, node *yaml.Node) (checkoutStep, bool) {
	var uses, with *yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		switch key.Value {
		case "uses":
			uses = value
		case "with":
			with = value
		}
	}
	if uses == nil || uses.Kind != yaml.ScalarNode {
		return checkoutStep{}, false
	}
	action, _, _ := strings.Cut(uses.Value, "@")
	if action != checkoutAction {
		return checkoutStep{}, false
	}
	step := checkoutStep{file: file, line: uses.Line}
	if with == nil || with.Kind != yaml.MappingNode {
		return step, true
	}
	for i := 0; i+1 < len(with.Content); i += 2 {
		if with.Content[i].Value != checkoutCredentialKey {
			continue
		}
		step.declared = true
		step.value = with.Content[i+1].Value
	}
	return step, true
}
