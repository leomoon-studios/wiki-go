package frontmatter

import (
	"strings"
	"testing"
)

func TestRenderKanbanKeepsBoardsNextToOtherContent(t *testing.T) {
	const board = "#### Main\n\n##### Todo\n- [ ] Alpha\n\n##### Done\n- [x] Old\n"
	const secondBoard = "#### Second\n\n##### Later\n- [ ] Beta\n"

	tests := []struct {
		name   string
		input  string
		boards int
		// want lists fragments in the order they must appear.
		want []string
	}{
		{"board alone", board, 1, []string{"Alpha", "Old"}},
		{"text after", board + "\nClosing text.\n", 1, []string{"Alpha", "Old", "<p>Closing text.</p>"}},
		{"text before without blank line", "Intro text.\n" + board, 1, []string{"<p>Intro text.</p>", "Alpha", "Old"}},
		{"two boards in a row", board + "\n" + secondBoard, 2, []string{"Alpha", "Old", "Beta"}},
		{"text between boards", board + "\nBetween.\n\n" + secondBoard, 2, []string{"Old", "<p>Between.</p>", "Beta"}},
		{"list before without blank line", "- item\n" + board, 1, []string{"<li>item</li>", "</ul>", "Alpha"}},
		{"table before without blank line", "| a |\n|---|\n| 1 |\n" + board, 1, []string{"<td>1</td>", "</table>", "Alpha"}},
		{"rule after", board + "\n---\n", 1, []string{"Alpha", "Old", "<hr>"}},
		{"text inside a column", strings.Replace(board, "Todo\n", "Todo\nNote.\n", 1), 1, []string{"Todo", "Note.", "Alpha"}},
		{"heading without columns", "#### Notes\n\nPlain text.\n", 1, []string{"Notes", "<p>Plain text.</p>"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RenderKanbanBasic(tt.input)

			if strings.Contains(got, "WIKIGOKANBAN") {
				t.Errorf("board placeholder leaked into the page:\n%s", got)
			}
			if count := strings.Count(got, `class="kanban-container"`); count != tt.boards {
				t.Errorf("rendered %d boards, want %d:\n%s", count, tt.boards, got)
			}
			rest := got
			for _, want := range tt.want {
				_, after, found := strings.Cut(rest, want)
				if !found {
					t.Fatalf("missing or out of order %q:\n%s", want, got)
				}
				rest = after
			}
		})
	}
}
