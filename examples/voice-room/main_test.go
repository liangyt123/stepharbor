package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func openFixture(t *testing.T, path string, timeout time.Duration) (*application, func()) {
	t.Helper()
	a, closeDB, err := openApp(context.Background(), path, timeout)
	if err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("voice-room integration requires CGO")
		}
		t.Fatal(err)
	}
	return a, func() {
		if err := closeDB(); err != nil {
			t.Error(err)
		}
	}
}

func startWorker(t *testing.T, a *application) func() {
	t.Helper()
	w, err := a.newWorker()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	return func() { cancel(); <-done }
}

func request(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func expect(t *testing.T, handler http.Handler, method, path, body string, status int, target any) {
	t.Helper()
	w := request(handler, method, path, body)
	if w.Code != status {
		t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if target != nil {
		if err := json.Unmarshal(w.Body.Bytes(), target); err != nil {
			t.Fatal(err)
		}
	}
}

func eventually(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !check() {
		if !time.Now().Before(deadline) {
			t.Fatal("condition timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestVoiceRoomFlowSurvivesWorkerRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "voice-room.db")
	func() {
		a, closeDB := openFixture(t, path, 20*time.Second)
		defer closeDB()
		stop := startWorker(t, a)
		defer stop()
		handler := a.routes()
		var rooms []room
		expect(t, handler, "GET", "/rooms?speaker=lin", "", 200, &rooms)
		if len(rooms) != 2 || rooms[0].ID != "quiet" {
			t.Fatalf("unexpected recommendation order: %+v", rooms)
		}
		var match session
		const body = `{"id":"round-one","room":"quiet","speaker":"lin"}`
		expect(t, handler, "POST", "/matches", body, 202, &match)
		if match.Status != reserved || match.Partner != "riley" {
			t.Fatalf("unexpected match: %+v", match)
		}
		expect(t, handler, "POST", "/matches", body, 202, nil)
		expect(t, handler, "POST", "/matches", `{"id":"round-one","room":"lounge","speaker":"lin"}`, 409, nil)
		expect(t, handler, "GET", "/rooms?speaker=lin", "", 200, &rooms)
		if len(rooms) != 1 || rooms[0].ID != "lounge" {
			t.Fatalf("full room remained eligible: %+v", rooms)
		}
		expect(t, handler, "POST", "/sessions/round-one/join", `{"speaker":"alex"}`, 403, nil)
		expect(t, handler, "POST", "/sessions/round-one/join", `{"speaker":"lin"}`, 202, nil)
		eventually(t, func() bool {
			var count int64
			if err := a.db.Table("workflow_jobs").Where("id = ? AND wait_key = ?", "round-one", joinKey).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			return count == 1
		})
	}()

	a, closeDB := openFixture(t, path, 20*time.Second)
	defer closeDB()
	stop := startWorker(t, a)
	defer stop()
	handler := a.routes()
	const pathSession = "/sessions/round-one"
	var match session
	expect(t, handler, "GET", pathSession, "", 200, &match)
	if !match.JoinedFirst || match.JoinedPeer || match.Status != reserved {
		t.Fatalf("partial join was not restored: %+v", match)
	}
	expect(t, handler, "POST", pathSession+"/join", `{"speaker":"riley"}`, 202, nil)
	expect(t, handler, "POST", pathSession+"/join", `{"speaker":"riley"}`, 202, nil)
	eventually(t, func() bool {
		expect(t, handler, "GET", pathSession, "", 200, &match)
		return match.Status == active
	})
	expect(t, handler, "POST", pathSession+"/leave", `{"speaker":"lin"}`, 202, nil)
	expect(t, handler, "POST", pathSession+"/leave", `{"speaker":"riley"}`, 202, nil)
	for _, speakerID := range []string{"lin", "riley"} {
		var points map[string]int
		expect(t, handler, "GET", "/speakers/"+speakerID+"/points", "", 200, &points)
		if points["points"] != 10 {
			t.Fatalf("%s has %d points, want 10", speakerID, points["points"])
		}
	}
	var rooms []room
	expect(t, handler, "GET", "/rooms?speaker=lin", "", 200, &rooms)
	if len(rooms) != 2 || rooms[0].ID != "quiet" || rooms[0].Used != 0 {
		t.Fatalf("seats not released on leave: %+v", rooms)
	}
}

func TestVoiceRoomConcurrentReservationAndTimeout(t *testing.T) {
	a, closeDB := openFixture(t, filepath.Join(t.TempDir(), "voice-room.db"), 300*time.Millisecond)
	defer closeDB()
	handler := a.routes()
	// Keep the worker stopped until both reservations have competed for the room.
	inputs := []string{
		`{"id":"lin-try","room":"quiet","speaker":"lin"}`,
		`{"id":"mei-try","room":"quiet","speaker":"mei"}`,
	}
	var wg sync.WaitGroup
	replies := make(chan *httptest.ResponseRecorder, len(inputs))
	for _, body := range inputs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			replies <- request(handler, "POST", "/matches", body)
		}()
	}
	wg.Wait()
	close(replies)
	var winner session
	var conflicts int
	for w := range replies {
		switch w.Code {
		case http.StatusAccepted:
			if winner.ID != "" {
				t.Fatal("both pairs reserved the same two seats")
			}
			if err := json.Unmarshal(w.Body.Bytes(), &winner); err != nil {
				t.Fatal(err)
			}
		case http.StatusConflict:
			conflicts++
		default:
			t.Fatalf("unexpected match response: %d %s", w.Code, w.Body)
		}
	}
	if winner.ID == "" || conflicts != 1 {
		t.Fatalf("winner=%+v conflicts=%d", winner, conflicts)
	}
	stop := startWorker(t, a)
	defer stop()
	path := "/sessions/" + winner.ID
	var current session
	eventually(t, func() bool {
		expect(t, handler, "GET", path, "", 200, &current)
		return current.Status == expired
	})
	expect(t, handler, "POST", path+"/join", `{"speaker":"`+winner.Partner+`"}`, 409, nil)
	for _, speakerID := range []string{winner.Requester, winner.Partner} {
		var points map[string]int
		expect(t, handler, "GET", "/speakers/"+speakerID+"/points", "", 200, &points)
		if points["points"] != 0 {
			t.Fatalf("expired session granted points: %+v", points)
		}
	}
	expect(t, handler, "POST", "/matches", `{"id":"after-timeout","room":"quiet","speaker":"`+winner.Requester+`"}`, 202, nil)
}

func TestVoiceRoomCancellationReleasesSeatsWithoutPoints(t *testing.T) {
	a, closeDB := openFixture(t, filepath.Join(t.TempDir(), "voice-room.db"), 10*time.Second)
	defer closeDB()
	handler := a.routes()
	var match session
	expect(t, handler, "POST", "/matches", `{"id":"cancel-me","room":"quiet","speaker":"lin"}`, 202, &match)
	const path = "/sessions/cancel-me"
	expect(t, handler, "POST", path+"/cancel", `{"speaker":"riley"}`, 202, nil)
	expect(t, handler, "POST", path+"/join", `{"speaker":"lin"}`, 409, nil)
	stop := startWorker(t, a)
	defer stop()
	eventually(t, func() bool {
		expect(t, handler, "GET", path, "", 200, &match)
		return match.Status == canceled
	})
	expect(t, handler, "POST", path+"/cancel", `{"speaker":"riley"}`, 202, nil)
	var points map[string]int
	expect(t, handler, "GET", "/speakers/riley/points", "", 200, &points)
	if points["points"] != 0 {
		t.Fatalf("canceled session granted points: %+v", points)
	}
	expect(t, handler, "POST", "/matches", `{"id":"after-cancel","room":"quiet","speaker":"lin"}`, 202, nil)
}
