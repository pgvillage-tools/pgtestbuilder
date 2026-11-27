package main

import (
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Easter egg: type "nibble" in the filter of the Tables tab. A nibble is half a
// byte (and a nod to Nibble IT): a byte is shown and its low nibble is eaten,
// bit by bit, with a few numbers from the audit folder below it. It only shows
// a window: it reads nothing but the audit reports and changes nothing.

const easterEggWord = "nibble"

// eggByte is 'N' (0x4E = 0100 1110), for Nibble.
var eggBits = [8]byte{'0', '1', '0', '0', '1', '1', '1', '0'}

type eggStats struct {
	Builds   int
	First    time.Time
	Rows     int64
	Masked   int
	Unmasked int
}

// readEggStats counts the Builds in the audit folder (one .json per Build).
func readEggStats(dir string) eggStats {
	var st eggStats
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var a struct {
			Time   time.Time      `json:"time"`
			Counts map[string]int `json:"counts"`
			Tables []struct {
				Rows int64 `json:"rows"`
			} `json:"tables"`
		}
		if json.Unmarshal(b, &a) != nil || a.Time.IsZero() || a.Counts == nil {
			continue // not an audit report
		}
		st.Builds++
		if st.First.IsZero() || a.Time.Before(st.First) {
			st.First = a.Time
		}
		for _, t := range a.Tables {
			st.Rows += t.Rows
		}
		st.Masked += a.Counts[MaskMasked]
		st.Unmasked += a.Counts[MaskNoRule] + a.Counts[MaskNotApplied]
	}
	return st
}

func (st eggStats) text() string {
	if st.Builds == 0 {
		return "No Builds yet. The first test database is waiting for you."
	}
	unmasked := fmt.Sprint(st.Unmasked)
	if st.Unmasked == 0 {
		unmasked = "0 — not one"
	}
	return fmt.Sprintf("Builds so far:  %d (the first on %s)\nRows copied:  %s\nColumns masked:  %s\nSensitive columns left unmasked:  %s",
		st.Builds, st.First.Format("2 January 2006"), fmtCount(st.Rows), fmtCount(int64(st.Masked)), unmasked)
}

// showEasterEgg opens the "byte-sized credits" window.
func (u *appUI) showEasterEgg(onClosed func()) {
	primary := theme.Color(theme.ColorNamePrimary)
	fg := theme.Color(theme.ColorNameForeground)
	gone := theme.Color(theme.ColorNameDisabled)
	none := color.Transparent

	boxes := make([]*canvas.Rectangle, 8)
	digits := make([]*canvas.Text, 8)
	cells := make([]fyne.CanvasObject, 0, 9)
	for i := range boxes {
		boxes[i] = canvas.NewRectangle(primary)
		boxes[i].CornerRadius = 6
		boxes[i].SetMinSize(fyne.NewSize(38, 46))
		digits[i] = canvas.NewText(string(eggBits[i]), color.White)
		digits[i].TextSize = 24
		digits[i].TextStyle = fyne.TextStyle{Bold: true, Monospace: true}
		digits[i].Alignment = fyne.TextAlignCenter
		cells = append(cells, container.NewStack(boxes[i], container.NewCenter(digits[i])))
		if i == 3 {
			cells = append(cells, widget.NewLabel(" ")) // between the two nibbles
		}
	}
	bits := container.NewCenter(container.NewHBox(cells...))

	caption := canvas.NewText("", fg)
	caption.TextSize = 15
	caption.TextStyle = fyne.TextStyle{Italic: true}
	caption.Alignment = fyne.TextAlignCenter

	title := canvas.NewText("pgTestBuilder "+version, fg)
	title.TextSize = 22
	title.TextStyle = fyne.TextStyle{Bold: true}
	title.Alignment = fyne.TextAlignCenter

	credits := widget.NewLabelWithStyle("Made by Robert at Nibble IT, with a little help from Claude.\n"+
		"Small, safe test databases, one byte at a time.", fyne.TextAlignCenter, fyne.TextStyle{})
	stats := widget.NewLabelWithStyle(readEggStats(u.auditDir()).text(), fyne.TextAlignCenter, fyne.TextStyle{})

	content := container.NewVBox(title, widget.NewSeparator(), bits, caption, widget.NewSeparator(), credits, stats)

	stop := make(chan struct{})
	d := dialog.NewCustom("A byte-sized secret", "Burp. Close", content, u.w)
	d.SetOnClosed(func() {
		close(stop)
		if onClosed != nil {
			onClosed()
		}
	})

	set := func(i int, eaten bool) {
		if eaten {
			boxes[i].FillColor, boxes[i].StrokeColor, boxes[i].StrokeWidth = none, gone, 2
			digits[i].Text = ""
		} else {
			boxes[i].FillColor, boxes[i].StrokeWidth = primary, 0
			digits[i].Text = string(eggBits[i])
		}
		boxes[i].Refresh()
		digits[i].Refresh()
	}
	say := func(s string) {
		caption.Text = s
		caption.Refresh()
	}

	// one round: show the byte, eat the low nibble bit by bit, pause, again
	go func() {
		steps := []func(){
			func() {
				for i := range boxes {
					set(i, false)
				}
				say("0100 1110  =  0x4E  =  'N' for Nibble")
			},
			func() {}, func() {},
			func() { set(7, true); say("nom") },
			func() { set(6, true); say("nom nom") },
			func() { set(5, true); say("nom nom nom") },
			func() { set(4, true); say("nom nom nom nom") },
			func() { say("Half a byte left. That's a nibble.") },
			func() {}, func() {},
		}
		tick := time.NewTicker(600 * time.Millisecond)
		defer tick.Stop()
		for n := 0; ; n++ {
			step := steps[n%len(steps)]
			fyne.Do(step)
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
	d.Show()
}

// isEasterEgg: the filter text that opens the easter egg.
func isEasterEgg(s string) bool { return strings.EqualFold(strings.TrimSpace(s), easterEggWord) }
