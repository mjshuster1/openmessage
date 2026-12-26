package app

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"

	"github.com/maxghenis/openmessage/internal/db"
)

// flakyGM fails its first requests the way a phone that went quiet does.
type flakyGM struct {
	*mockGMClient
	failLists, failFetches int
	lists                  int
	entered, release       chan struct{}
}

func (g *flakyGM) ListConversationsWithCursor(count int, folder gmproto.ListConversationsRequest_Folder, cursor *gmproto.Cursor) (*gmproto.ListConversationsResponse, error) {
	g.lists++
	if g.lists == 1 && g.entered != nil {
		close(g.entered)
		<-g.release
	}
	if g.failLists > 0 {
		g.failLists--
		return nil, errors.New("phone did not respond to request in 35s")
	}
	return g.mockGMClient.ListConversationsWithCursor(count, folder, cursor)
}

func (g *flakyGM) FetchMessages(conversationID string, count int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
	if g.failFetches > 0 {
		g.failFetches--
		return nil, errors.New("phone did not respond to request in 35s")
	}
	return g.mockGMClient.FetchMessages(conversationID, count, cursor)
}

const gapStart = int64(100_000_000)

// newGapApp has one stored text, then 40 more on the phone (two pages).
func newGapApp(t *testing.T) (*App, *flakyGM) {
	t.Helper()
	delays := reconcileRetryDelays
	reconcileRetryDelays = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	var newest, older []*gmproto.Message
	for i := 40; i >= 0; i-- {
		m := makeMsg(fmt.Sprintf("m%d", i), "c1", "text", gapStart+int64(i)*60_000)
		if i > 20 {
			newest = append(newest, m)
		} else {
			older = append(older, m)
		}
	}
	gm := &flakyGM{mockGMClient: &mockGMClient{
		conversations: map[gmproto.ListConversationsRequest_Folder][][]*gmproto.Conversation{
			gmproto.ListConversationsRequest_INBOX: {{makeConv("c1", "Alice")}},
		},
		messages: map[string][][]*gmproto.Message{"c1": {newest, older}},
	}}
	a := newTestApp(t, gm.mockGMClient)
	a.gmClient = gm
	a.Connected.Store(true)
	t.Cleanup(func() {
		a.stopReconcileRetries()
		for a.reconcileRunning.Load() {
			time.Sleep(time.Millisecond)
		}
		reconcileRetryDelays = delays
	})
	storeGapText(t, a, "m0", gapStart)
	return a, gm
}

func storeGapText(t *testing.T, a *App, id string, ts int64) {
	t.Helper()
	if err := a.Store.UpsertMessage(&db.Message{MessageID: id, ConversationID: "c1", Body: "text", TimestampMS: ts}); err != nil {
		t.Fatal(err)
	}
}

func waitForAllTexts(t *testing.T, a *App) {
	t.Helper()
	count := 0
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		msgs, err := a.Store.GetMessagesByConversation("c1", 100)
		if err != nil {
			t.Fatal(err)
		}
		since, _ := a.googleGapSince()
		if count = len(msgs); count == 41 && since == 0 && !a.reconcileRunning.Load() {
			return
		}
	}
	t.Fatalf("stored %d texts, want 41 and the gap closed", count)
}

func TestFailedReconcileRetriesBelowNewerLiveTexts(t *testing.T) {
	for name, fail := range map[string]func(*flakyGM){
		"list fails":        func(g *flakyGM) { g.failLists = 2 },
		"thread fails":      func(g *flakyGM) { g.failFetches = 1 },
		"nothing to answer": func(g *flakyGM) {},
	} {
		t.Run(name, func(t *testing.T) {
			a, gm := newGapApp(t)
			fail(gm)
			a.RecordGooglePhoneResponding(false)
			storeGapText(t, a, "m40", gapStart+40*60_000) // arrives live, above the gap
			a.RecordGooglePhoneResponding(true)
			a.StartRecentReconcile("phone_responding_again")
			waitForAllTexts(t, a)
		})
	}
}

func TestReconcileAskedForDuringAnotherRunsAfterIt(t *testing.T) {
	a, gm := newGapApp(t)
	gm.entered, gm.release = make(chan struct{}), make(chan struct{})
	a.StartRecentReconcile("first")
	<-gm.entered
	a.noteGoogleGap()
	if a.StartRecentReconcile("second") {
		t.Fatal("two reconciles at once")
	}
	close(gm.release)
	waitForAllTexts(t, a)
	if gm.lists != 2 {
		t.Fatalf("lists = %d, want 2", gm.lists)
	}
}

func TestReconcileHeldBackByABackfillRunsAfterIt(t *testing.T) {
	a, _ := newGapApp(t)
	if !a.beginBackfill() {
		t.Fatal("backfill refused")
	}
	a.StartRecentReconcile("listen_recovered")
	a.endBackfill()
	waitForAllTexts(t, a)
}

func TestReconcileRetriesStop(t *testing.T) {
	a, gm := newGapApp(t)
	gm.failLists = 1000
	a.StartRecentReconcile("listen_recovered")
	time.Sleep(300 * time.Millisecond)
	a.reconcileGap.mu.Lock()
	lists, since := gm.lists, a.reconcileGap.sinceMS
	a.reconcileGap.mu.Unlock()
	if lists != 1+len(reconcileRetryDelays) {
		t.Fatalf("tried %d times, want %d", lists, 1+len(reconcileRetryDelays))
	}
	if since == 0 {
		t.Fatal("forgot the gap; the next reconnect must still fill it")
	}
}
