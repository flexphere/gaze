package tui

import (
	"bytes"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func newAckTestModel() (Model, *mockRenderFrame) {
	m := newTestModel()
	m.EnableFrameAck()
	return m, m.renderFrame.(*mockRenderFrame)
}

func sendMsgs(t *testing.T, m Model, msgs ...tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, msg := range msgs {
		var next tea.Model
		next, cmd = m.Update(msg)
		m = next.(Model)
	}
	return m, cmd
}

func runeKey(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func altKey(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Alt: true}
}

// okReply is a graphics reply as Bubbletea reports it.
var okReply = []tea.Msg{altKey("_"), runeKey("Gi=3;OK"), altKey("\\")}

// replyRecorder runs frameAck's reply parser on the messages Bubbletea
// produces from raw input.
type replyRecorder struct {
	ack     *frameAck
	replies *int
	keys    *[]string
}

func (r replyRecorder) Init() tea.Cmd { return nil }
func (r replyRecorder) View() string  { return "" }
func (r replyRecorder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		consumed, done := r.ack.consumeReplyKey(key)
		if done {
			*r.replies++
		}
		if !consumed {
			*r.keys = append(*r.keys, key.String())
		}
	}
	return r, nil
}

func TestFrameAck_ParsesRepliesFromBubbleteaInput(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantReplies int
		wantKeys    []string
	}{
		{"OK reply between keys", "a\x1b_Gi=3;OK\x1b\\s", 1, []string{"a", "s"}},
		{"error reply with spaces", "\x1b_Gi=3;ENOENT:image not found\x1b\\", 1, nil},
		{"two replies", "\x1b_Gi=3;OK\x1b\\\x1b_Gi=4,p=1;OK\x1b\\", 2, nil},
		{"alt+_ typed by the user", "\x1b_\x1b[A", 0, []string{"up"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replies := 0
			var keys []string
			rec := replyRecorder{ack: &frameAck{}, replies: &replies, keys: &keys}
			p := tea.NewProgram(rec, tea.WithInput(bytes.NewBufferString(tt.input)), tea.WithOutput(&bytes.Buffer{}))
			go func() {
				time.Sleep(200 * time.Millisecond)
				p.Quit()
			}()
			if _, err := p.Run(); err != nil {
				t.Fatal(err)
			}
			if replies != tt.wantReplies {
				t.Errorf("replies = %d, want %d", replies, tt.wantReplies)
			}
			if strings.Join(keys, " ") != strings.Join(tt.wantKeys, " ") {
				t.Errorf("keys = %q, want %q", keys, tt.wantKeys)
			}
		})
	}
}

func TestFrameAck_KeysWhileWaitingRenderOnceAfterReply(t *testing.T) {
	m, rf := newAckTestModel()

	m, cmd := sendMsgs(t, m, runeKey("+"))
	if cmd == nil || !m.ack.waiting {
		t.Fatal("sending a frame does not wait for the reply")
	}
	if m.renderedFrame != "rendered" {
		t.Fatalf("renderedFrame = %q, want %q", m.renderedFrame, "rendered")
	}

	m, _ = sendMsgs(t, m, runeKey("+"), runeKey("+"))
	if rf.executeCnt != 1 {
		t.Fatalf("Execute called %d times while waiting, want 1", rf.executeCnt)
	}

	m, cmd = sendMsgs(t, m, okReply...)
	if rf.executeCnt != 2 {
		t.Errorf("Execute called %d times after the reply, want 2", rf.executeCnt)
	}
	if cmd == nil || !m.ack.waiting {
		t.Errorf("latest view is not sent after the reply")
	}
}

func TestFrameAck_ReplyWithoutChangesDropsFrame(t *testing.T) {
	m, rf := newAckTestModel()
	m, _ = sendMsgs(t, m, runeKey("+"))

	m, cmd := sendMsgs(t, m, okReply...)
	if cmd != nil || m.ack.waiting {
		t.Errorf("a frame was sent without changes")
	}
	if m.renderedFrame != "" {
		t.Errorf("renderedFrame = %q after the reply, want empty", m.renderedFrame)
	}
	if rf.executeCnt != 1 {
		t.Errorf("Execute called %d times, want 1", rf.executeCnt)
	}
}

func TestFrameAck_Timeout(t *testing.T) {
	m, rf := newAckTestModel()
	m, _ = sendMsgs(t, m, runeKey("+"), runeKey("+"))

	m, _ = sendMsgs(t, m, frameAckTimeoutMsg{seq: m.ack.seq - 1})
	if !m.ack.waiting {
		t.Fatalf("timeout of an older frame stopped waiting")
	}

	m, _ = sendMsgs(t, m, frameAckTimeoutMsg{seq: m.ack.seq})
	if rf.executeCnt != 2 {
		t.Errorf("Execute called %d times after the timeout, want 2", rf.executeCnt)
	}
	if !m.ack.silent {
		t.Errorf("terminal is not marked silent after a timeout")
	}

	// A reply brings back the normal timeout.
	m, _ = sendMsgs(t, m, okReply...)
	if m.ack.silent {
		t.Errorf("terminal stays silent after a reply")
	}
}

func TestFrameAck_QuitWaitsForReply(t *testing.T) {
	m, _ := newAckTestModel()
	m, _ = sendMsgs(t, m, runeKey("+"))
	m, _ = sendMsgs(t, m, okReply...)
	m, _ = sendMsgs(t, m, runeKey("+"))

	m, cmd := sendMsgs(t, m, runeKey("q"))
	if cmd != nil {
		t.Fatalf("quit while waiting returned a command")
	}
	_, cmd = sendMsgs(t, m, okReply...)
	if cmd == nil {
		t.Fatal("no quit after the reply")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("command after the reply is not quit")
	}
}

func TestFrameAck_QuitBeforeFirstReply(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{false: "reply", true: "timeout"}[timeout], func(t *testing.T) {
			m, _ := newAckTestModel()
			m, _ = sendMsgs(t, m, runeKey("+"))
			m, cmd := sendMsgs(t, m, runeKey("q"))
			if cmd != nil || !m.ack.quitting {
				t.Fatal("quit did not wait for the first reply")
			}
			if timeout {
				m, cmd = sendMsgs(t, m, frameAckTimeoutMsg{seq: m.ack.seq})
			} else {
				m, cmd = sendMsgs(t, m, okReply...)
			}
			if cmd == nil {
				t.Fatal("quit did not finish")
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("command is not quit")
			}
		})
	}
}

func TestFrameAck_View(t *testing.T) {
	m, _ := newAckTestModel()
	m, _ = sendMsgs(t, m, runeKey("+"))

	view := m.View()
	lines := strings.Split(view, "\n")
	if got, want := len(lines), m.viewport.TermHeight+1; got != want {
		t.Fatalf("line count = %d, want %d", got, want)
	}
	for i, l := range lines[:len(lines)-1] {
		if l != "" {
			t.Errorf("line %d = %q, want empty", i, l)
		}
	}
	wantLast := saveCursor + "rendered" + restoreCursor + m.statusBar()
	if got := lines[len(lines)-1]; got != wantLast {
		t.Errorf("last line = %q, want frame before the status bar %q", got, wantLast)
	}

	// The status bar changes while waiting, but the view stays frozen so that
	// the frame is not sent again.
	m, _ = sendMsgs(t, m, runeKey("+"))
	if got := m.View(); got != view {
		t.Errorf("view changed while waiting:\n got %q\nwant %q", got, view)
	}
}

func TestFrameAck_IgnoresRepliesToOtherFrames(t *testing.T) {
	m, rf := newAckTestModel()
	rf.output = "\x1b[H\x1b_Gi=5,a=T,f=32,m=0;AAAA\x1b\\"
	m, _ = sendMsgs(t, m, runeKey("+"))

	m, _ = sendMsgs(t, m, altKey("_"), runeKey("Gi=4;OK"), altKey("\\"))
	if !m.ack.waiting {
		t.Fatalf("a reply to image 4 ended the wait for image 5")
	}

	m, _ = sendMsgs(t, m, altKey("_"), runeKey("Gi=5;OK"), altKey("\\"))
	if m.ack.waiting {
		t.Errorf("the reply to image 5 did not end the wait")
	}
}

func TestFrameAck_IgnoresTimedOutFrameReply(t *testing.T) {
	m, rf := newAckTestModel()
	rf.output = "\x1b_Gi=5,a=T,f=32,m=0;AAAA\x1b\\"
	m, _ = sendMsgs(t, m, runeKey("+"))
	m, _ = sendMsgs(t, m, frameAckTimeoutMsg{seq: m.ack.seq})
	rf.output = "\x1b_Gi=6,a=T,f=32,m=0;AAAA\x1b\\"
	m, _ = sendMsgs(t, m, runeKey("+"))
	m, _ = sendMsgs(t, m, altKey("_"), runeKey("Gi=5;OK"), altKey("\\"))
	if !m.ack.waiting {
		t.Fatal("late reply ended the wait for the next frame")
	}
	m, _ = sendMsgs(t, m, altKey("_"), runeKey("Gi=6;OK"), altKey("\\"))
	if m.ack.waiting {
		t.Fatal("current frame reply did not end the wait")
	}
}
