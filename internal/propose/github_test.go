package propose

import (
	"strings"
	"testing"

	"github.com/gjed/okf-operator/internal/write"
)

// A description saved with CRLF line endings is repaired like one with LF,
// over the same range.
func TestRepairReadsACRLFBody(t *testing.T) {
	for name, tc := range map[string]struct{ body, from string }{
		"source range":      {twoRanges(), testFrom},
		"reconcile section": {twoRanges() + reconcileRange(), ""},
	} {
		t.Run(name, func(t *testing.T) {
			c := newConflictFixture(t)
			c.fake.SetPullBody(testKB, c.pull.Number, strings.ReplaceAll(tc.body, "\n", "\r\n"))
			var err error
			if c.pull, err = c.knowledge(t).OpenPull(t.Context(), "acme:"+botBranch, "main"); err != nil {
				t.Fatal(err)
			}
			got, err := c.repair(t, c.regenerate(t, write.ResultChanged, regenA))
			if err != nil {
				t.Fatal(err)
			}
			if len(c.calls) != 1 || c.calls[0].from != tc.from || c.calls[0].to != testTo {
				t.Fatalf("regenerate calls = %+v, want one over %q..%s", c.calls, tc.from, testTo)
			}
			if files := c.fake.Files(testKB, got.Head); files["docs/a.md"] != regenA {
				t.Errorf("page = %q", files["docs/a.md"])
			}
		})
	}
}
