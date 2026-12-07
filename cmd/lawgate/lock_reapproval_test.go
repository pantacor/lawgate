package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pantacor/lawgate/inventory"
)

type reapprovalCase struct {
	name string
	// trailers end the commit message of the change; BASE stands for the
	// base commit's ID.
	trailers string
	// newProof rewrites the proof with the code, so the lock entry changes.
	newProof bool
	passes   bool
	want     []string
	unwanted string
}

const brokenWallet = "package wallet\nfunc Pay(balance, price int) error { return nil }\n"

func TestReplaySkipsAProofTheOwnerReapproved(t *testing.T) {
	approved := "Rule-change-approves: " + anchoredLaw + "\nRule-change-approved-by: @owner"
	cases := []reapprovalCase{
		{name: "re-approved new proof", trailers: approved, newProof: true, passes: true, want: []string{anchoredLaw + " (., LAWS.md): proof re-approved by @owner in "}},
		{name: "re-approval in a list", trailers: "Rule-change-approves: other-law, " + anchoredLaw + "\nRule-change-approved-by: @owner", newProof: true, want: []string{"names other-law, which is not a law agreed at the base"}, unwanted: "the approved proof of"},
		{name: "unchanged proof", trailers: approved, want: []string{"the approved proof of " + anchoredLaw + " fails against this change"}, unwanted: "re-approved"},
		{name: "no trailer", newProof: true, want: []string{"the approved proof of " + anchoredLaw + " fails against this change"}},
		{name: "unknown law", trailers: "Rule-change-approves: never-overspent\nRule-change-approved-by: @owner", newProof: true, want: []string{"names never-overspent, which is not a law agreed at the base", "the approved proof of " + anchoredLaw}},
		{name: "no approved-by", trailers: "Rule-change-approves: " + anchoredLaw, newProof: true, want: []string{"Rule-change-approves requires a Rule-change-approved-by audit trailer", "the approved proof of " + anchoredLaw}},
		{name: "commit reference", trailers: "Rule-change-approves: BASE\nRule-change-approved-by: @owner", newProof: true, want: []string{"the approved proof of " + anchoredLaw}, unwanted: "not a law agreed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { checkReapproval(t, tc) })
	}
}

func checkReapproval(t *testing.T, tc reapprovalCase) {
	root := anchoredFixture(t)
	base := commitAnchoredFixture(t, root)
	writeFixture(t, root, "wallet.go", brokenWallet)
	if tc.newProof {
		rewriteWalletHelper(t, root)
	}
	writeAnchoredLock(t, root)
	commitChange(t, root, strings.ReplaceAll(tc.trailers, "BASE", base))
	if tc.passes {
		if err := run(anchoredCheckArgs(root, base), io.Discard); err != nil {
			t.Fatalf("re-approved proof was replayed: %v", err)
		}
		return
	}
	directory := expectAnchoredCheckFailure(t, root, base)
	assertReport(t, directory, "laws-summary.md", tc.want...)
	assertReportLacks(t, directory, tc.unwanted)
}

// TestReplayReportsTheReapproval checks the replay's verdict for a skipped
// law: a pass that names the owner and the commit.
func TestReplayReportsTheReapproval(t *testing.T) {
	root := anchoredFixture(t)
	base := commitAnchoredFixture(t, root)
	writeFixture(t, root, "wallet.go", brokenWallet)
	rewriteWalletHelper(t, root)
	writeAnchoredLock(t, root)
	commitChange(t, root, "Rule-change-approves: "+anchoredLaw+"\nRule-change-approved-by: @owner")
	short := strings.TrimSpace(anchoredGit(t, root, "rev-parse", "--short", "HEAD"))
	config, err := inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	var result moduleResult
	checkAnchoredProofs(root, base, config, &result)
	want := verdict{replayPhase, passed, anchoredLaw + " (., LAWS.md): proof re-approved by @owner in " + short}
	if !slices.Contains(result.Verdicts, want) {
		t.Fatalf("verdicts %+v lack %+v", result.Verdicts, want)
	}
}

func commitChange(t *testing.T, root, trailers string) {
	t.Helper()
	args := []string{"commit", "-qam", "change the wallet"}
	if trailers != "" {
		args = append(args, "-m", trailers)
	}
	anchoredGit(t, root, args...)
}

func assertReportLacks(t *testing.T, directory, fragment string) {
	t.Helper()
	if fragment == "" {
		return
	}
	content, err := os.ReadFile(filepath.Join(directory, "laws-summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), fragment) {
		t.Errorf("laws-summary.md has %q", fragment)
	}
}
