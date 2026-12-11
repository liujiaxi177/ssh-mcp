package main

import (
	"strings"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// stripANSI turns the raw stdout bytes ssh_exec captured into the plain text a
// terminal would have shown. Escape sequences are dropped, and in-place line
// redraws are resolved the way a terminal resolves them: within a line a bare
// CR returns the cursor to column 0 and following runes overwrite the cells
// already there, BS steps back one column, and the erase-line sequences drop
// the cells they cover. So a progress bar that repaints the same line 100 times
// comes back as the single line the user would have seen, and a short frame
// painted over a longer one keeps the tail the terminal would have kept
// ("Downloading 100%" + CR + "Done" renders as "Doneloading 100%").
//
// The stream is walked with x/ansi's DEC parser, so sequence boundaries --
// including OSC/DCS/APC payloads, charset designations and colon-form SGR --
// are recognized by a real state machine instead of a pattern. Every sequence
// handler except the column-affecting ones is a no-op, which is what removes
// the styling.
//
// Scope: this models a single line at a time. Redraws that move the cursor
// between lines (cursor-up, reverse index) are not replayed, so a multi-line
// progress display still comes back as its frames; ssh_exec is documented for
// commands that finish, and full-screen programs belong on ssh_send_command.
func stripANSI(s string) string {
	var (
		out  strings.Builder
		line []rune // cells of the line being drawn
		col  int    // cursor column within that line
	)

	put := func(r rune) {
		for len(line) < col {
			line = append(line, ' ')
		}
		if col < len(line) {
			line[col] = r
		} else {
			line = append(line, r)
		}
		col++
	}

	p := ansi.NewParser()
	p.SetHandler(ansi.Handler{
		Print: put,
		Execute: func(b byte) {
			switch b {
			case '\n':
				out.WriteString(string(line))
				out.WriteByte('\n')
				line, col = line[:0], 0
			case '\r':
				col = 0
			case '\b':
				if col > 0 {
					col--
				}
			case '\t':
				// Tabs advance to the next 8-column stop, so they become the
				// spaces a terminal would have shown.
				for stop := (col/8 + 1) * 8; col < stop; {
					put(' ')
				}
			}
		},
		HandleCsi: func(cmd ansi.Cmd, params ansi.Params) {
			if cmd.Prefix() != 0 {
				return
			}
			switch cmd.Final() {
			case 'K': // erase in line
				n, _, _ := params.Param(0, 0)
				switch n {
				case 0: // cursor to end of line
					if col < len(line) {
						line = line[:col]
					}
				case 1: // start of line through cursor
					for i := 0; i <= col && i < len(line); i++ {
						line[i] = ' '
					}
				case 2: // whole line
					line = line[:0]
				}
			case 'G': // cursor horizontal absolute, 1-based
				n, _, _ := params.Param(0, 1)
				if n < 1 {
					n = 1
				}
				col = n - 1
			case 'C': // cursor forward
				n, _, _ := params.Param(0, 1)
				col += max(n, 1)
			case 'D': // cursor back
				n, _, _ := params.Param(0, 1)
				col = max(col-max(n, 1), 0)
			}
		},
	})

	for i := range len(s) {
		p.Advance(s[i])
	}
	out.WriteString(string(line))

	return out.String()
}

// renderScreen returns the full visible screen of the emulator as a string,
// using a newline between rows. With styled=false the rows are plain text:
// the emulator has already resolved cursor moves, clears and scrolling into a
// cell grid, so dropping the styling loses no layout. With styled=true the
// cell styling is re-emitted as ANSI sequences, which is only needed when
// colors or inverse video carry meaning (a TUI's selected row, htop's
// highlight, a colored diff).
func renderScreen(emulator *cvt.SafeEmulator, styled bool) string {
	rows := make([]string, emulator.Height())
	for y := range emulator.Height() {
		rows[y] = renderLine(emulator, y, styled)
	}

	return strings.Join(rows, "\n")
}

// renderLine renders a single row of the emulator. In styled mode it emits a
// style sequence only when the style changes between cells and ends the line
// with an ANSI reset to avoid bleeding styles into the next row; in plain mode
// it writes the cell contents alone.
func renderLine(emulator *cvt.SafeEmulator, y int, styled bool) string {
	var builder strings.Builder
	var lastStyle uv.Style

	for x := range emulator.Width() {
		cell := emulator.CellAt(x, y)
		if cell == nil {
			builder.WriteByte(' ')
			continue
		}

		if styled && (x == 0 || !cell.Style.Equal(&lastStyle)) {
			builder.WriteString(cell.Style.String())
			lastStyle = cell.Style
		}

		if cell.Content == "" {
			builder.WriteByte(' ')
		} else {
			builder.WriteString(cell.Content)
		}
	}

	if styled && builder.Len() > 0 {
		builder.WriteString(ansiReset)
	}

	return builder.String()
}
