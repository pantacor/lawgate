package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/pantacor/lawgate/lawslock"
	"github.com/pantacor/lawgate/review"
)

// reapproval is the owner's re-approval of a law's proof: the commit of the
// change that names the law in a Rule-change-approves trailer.
type reapproval struct {
	owner  string
	commit string
}

// reapprovals are the laws whose proofs the commits of BASE..HEAD re-approve,
// by law name, and the trailers that break the audit rules.
type reapprovals struct {
	laws     map[string]reapproval
	problems []string
}

// A Rule-change-approves value that looks like a commit ID approves an
// earlier commit (the audit note rule-changes prints), not a law.
var commitReference = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

func readReapprovals(root, base string) (reapprovals, error) {
	found := reapprovals{laws: make(map[string]reapproval)}
	commits, err := review.Commits(root, base, "HEAD")
	if err != nil {
		return found, err
	}
	for _, commit := range commits {
		found.add(commit)
	}
	return found, nil
}

// add reads one commit's trailers. Commits come newest first, so the newest
// re-approval of a law is the one reported.
func (found *reapprovals) add(commit review.Commit) {
	names := approvedLawNames(commit.Trailers[review.RuleApprovesTrailer])
	if len(names) == 0 {
		return
	}
	owners := slices.DeleteFunc(slices.Clone(commit.Trailers[review.RuleChangeTrailer]), isBlank)
	if len(owners) == 0 {
		problem := fmt.Sprintf("%s: Rule-change-approves requires a Rule-change-approved-by audit trailer", commit.Short)
		found.problems = append(found.problems, problem)
		return
	}
	approval := reapproval{owner: strings.Join(owners, ", "), commit: commit.Short}
	for _, name := range names {
		if _, seen := found.laws[name]; !seen {
			found.laws[name] = approval
		}
	}
}

// approvedLawNames splits the trailer values (one law each, or a
// comma-separated list) and leaves out the commit references.
func approvedLawNames(values []string) []string {
	var names []string
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			names = append(names, strings.TrimSpace(name))
		}
	}
	return slices.DeleteFunc(names, func(name string) bool {
		return name == "" || commitReference.MatchString(name)
	})
}

func isBlank(value string) bool { return strings.TrimSpace(value) == "" }

// candidateEntries indexes the candidate's proof lock. A lock that does not
// decode is reported by the lock check, and then nothing is re-approved.
func candidateEntries(data []byte) map[lawslock.ID]lawslock.Entry {
	entries := make(map[lawslock.ID]lawslock.Entry)
	lock, err := lawslock.Decode(data)
	if err != nil {
		return entries
	}
	for _, entry := range lock.Laws {
		entries[entry.ID] = entry
	}
	return entries
}

// proofChanged tells whether the candidate's lock pins another proof for the
// law than the base's lock: a re-approval needs a new proof.
func proofChanged(base lawslock.Entry, candidate map[lawslock.ID]lawslock.Entry) bool {
	current, found := candidate[base.ID]
	if !found {
		return false
	}
	return current.Proof != base.Proof || !slices.Equal(current.Tests, base.Tests)
}

// reapprovalProblems lists the trailer problems and the law names no law
// agreed at the base carries (a typo must not pass silently).
func reapprovalProblems(found reapprovals, approved []lawslock.ApprovedLaw) []string {
	problems := slices.Clone(found.problems)
	for name, approval := range found.laws {
		known := slices.ContainsFunc(approved, func(law lawslock.ApprovedLaw) bool { return law.Entry.Law == name })
		if !known {
			problems = append(problems, fmt.Sprintf("%s: Rule-change-approves names %s, which is not a law agreed at the base", approval.commit, name))
		}
	}
	slices.Sort(problems)
	return problems
}
