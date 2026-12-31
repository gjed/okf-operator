package propose

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gjed/okf-operator/internal/write"
)

const (
	// maxNoteListBytes bounds each of the two lists of a rebuild note, so they
	// leave room for later sections and notes.
	maxNoteListBytes = MaxBody / 4
	// maxFailureReason is the most characters of an error a PR body shows.
	maxFailureReason = 500
	// failureNoteTimeout bounds the edit that records a failed rebuild.
	failureNoteTimeout = 15 * time.Second
)

// Rebuild is Repair for a bot PR whose rebuild box is ticked, conflicting or
// not. It regenerates every page of the PR on the default branch head and drops
// every other change of the bot branch, so manual edits go away. A page that is
// over the page limit or that write drops keeps the version of the old PR
// head, unless it conflicts.
//
// It unticks the box before anything else, so a rebuild that fails, or a
// process that dies, does not call the model again. A failure after that is
// added to the PR body, with the reason passed through redact.
func Rebuild(ctx context.Context, in RepairInput, redact func(string) string) (*Repaired, error) {
	number := in.Pull.Number
	pull, err := in.Knowledge.EditPR(ctx, number, untick(in.Pull.Body))
	if err != nil {
		return nil, fmt.Errorf("bot PR #%d: untick the rebuild box: %w", number, err)
	}
	if !pull.Open {
		return nil, fmt.Errorf("%w: bot PR #%d was merged or closed before its rebuild", ErrHeadMoved, number)
	}
	in.Pull, in.rebuild = pull, true
	out, err := Repair(ctx, in)
	if err == nil || out != nil {
		return out, err
	}
	// Also when the controller is stopped: the tick is gone, so say why.
	noteCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failureNoteTimeout)
	defer cancel()
	note := fmt.Sprintf("### Rebuild failed\n\nReason: %s\n\nCheck the box again to retry.\n", inert(redact(err.Error()), maxFailureReason))
	if nerr := addNote(noteCtx, in, func(int) string { return note }); nerr != nil {
		in.Logger.WarnContext(ctx, "write the failure of a rebuild in the PR body", "pr", number, "err", nerr)
	}
	return nil, err
}

// addNote appends a note to the body the PR has now: the rebuild took minutes,
// in which someone may have changed the text or ticked the box again. note gets
// the characters that are left. Unlike appendSection it drops no section, which
// would lose the PR's range: a note that does not fit is left out.
func addNote(ctx context.Context, in RepairInput, note func(room int) string) error {
	number := in.Pull.Number
	pull, err := in.Knowledge.ReadPull(ctx, number)
	if err != nil {
		return err
	}
	body := strings.TrimRight(withBox(pull.Body), "\n") + "\n\n"
	room := MaxBody - utf8.RuneCountInString(body)
	text := note(room)
	if utf8.RuneCountInString(text) > room {
		in.Logger.WarnContext(ctx, "no room for the note of a rebuild in the PR body", "pr", number)
		return nil
	}
	_, err = in.Knowledge.EditPR(ctx, number, body+text)
	return err
}

// keptEntries are the entries of take, the changes only the bot branch made,
// that a rebuild keeps: those of the pages rg left over the limit or dropped.
func keptEntries(rg *Regenerated, take map[string]*Entry) map[string]*Entry {
	unwritten := pagesWith(rg.Report, write.ResultDropped)
	for _, l := range rg.Left {
		if l.Reason == LeftOverLimit {
			unwritten[l.Path] = true
		}
	}
	kept := maps.Clone(take)
	maps.DeleteFunc(kept, func(p string, _ *Entry) bool { return !unwritten[p] })
	return kept
}

func rebuildMessage(defBranch, branch, from, to string, rg *Regenerated) string {
	msg := fmt.Sprintf("okf: rebuild %s on %s\n", branch, defBranch)
	if len(rg.Plan.Pages) == 0 {
		return msg
	}
	return msg + fmt.Sprintf("\nPages regenerated %s: %s\n", regeneratedHow(from, to), strings.Join(planPaths(rg.Plan), ", "))
}

// rebuildNote is the PR body note of a rebuild. Like repairNote it has no
// range marker. changed are the paths the PR changed before the rebuild: those
// that are not among its pages were dropped, and people may have named them.
// The lists are cut to keep the note within room bytes, if that is possible.
func rebuildNote(defBranch, defHead, from, to string, changed, kept []string, rg *Regenerated, room int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### Rebuild\n\nRebuilt on `%s` at `%s`, as asked with the checkbox. ", defBranch, short(defHead))
	if from == "" {
		fmt.Fprintf(&b, "The pages were regenerated from their provenance at `%s`, because the PR's source range cannot be used.\n", short(to))
	} else {
		fmt.Fprintf(&b, "The pages were regenerated over `%s..%s`.\n", short(from), short(to))
	}
	pages := pageLines(rg, defBranch, to, kept)
	lines := make([]string, 0, len(pages))
	for _, p := range slices.Sorted(maps.Keys(pages)) {
		lines = append(lines, pages[p])
	}
	var dropped []string
	for _, p := range changed {
		if _, ok := pages[p]; !ok {
			dropped = append(dropped, "- "+inert(p, maxFailureReason)+"\n")
		}
	}
	const droppedTitle = "Changes dropped from the PR, because these paths are not among its pages now:"
	// The pages leave room for the shortest form of the second list.
	b.WriteString(noteList("Pages:", lines, room-b.Len()-len(noteList(droppedTitle, dropped, 0))))
	b.WriteString(noteList(droppedTitle, dropped, room-b.Len()))
	return b.String()
}

// noteList returns lines under title, cut to room and maxNoteListBytes with the
// rest counted. The shortest list, without any line, ignores room.
func noteList(title string, lines []string, room int) string {
	if len(lines) == 0 {
		return ""
	}
	room = min(room, maxNoteListBytes)
	head := fmt.Sprintf("\n%s\n\n", title)
	if full := head + strings.Join(lines, ""); len(full) <= room {
		return full
	}
	more := func(n int) string { return fmt.Sprintf("- and %d more\n", n) }
	list := head
	for i, line := range lines {
		if len(list)+len(line)+len(more(len(lines)-i-1)) > room {
			return list + more(len(lines)-i)
		}
		list += line
	}
	return list
}
