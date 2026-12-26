package cmd

import (
	"bytes"
	"log"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/internal/playertest"
)

func TestSchedulePlaysURI(t *testing.T) {
	const uri = "http://radio.example/live"
	for _, fail := range []bool{false, true} {
		var logs bytes.Buffer
		log.SetOutput(&logs)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })
		client := &playertest.Client{Fail: map[string]bool{"StartPlayback": fail}}
		uris := newSchedulerUris(playertest.New(client, nil, nil), map[string]string{"0 8 * * *": uri})
		if len(uris) != 1 || uris[0].schedule != "0 8 * * *" {
			t.Fatalf("schedules = %+v, want the one configured", uris)
		}
		uris[0].callback()
		if want := []string{"StartPlayback " + uri}; !reflect.DeepEqual(client.Calls, want) {
			t.Errorf("client calls = %v, want %v", client.Calls, want)
		}
		if told := strings.Contains(logs.String(), uri); told != fail {
			t.Errorf("logs = %q with the playback failing: %t", logs.String(), fail)
		}
	}
}

func TestScheduler(t *testing.T) {
	if newScheduler(nil) != nil {
		t.Error("no schedule should give no scheduler")
	}
	var nilScheduler *scheduler
	nilScheduler.Start() // must not panic
	nilScheduler.Close()

	called := make(chan struct{}, 1)
	s := newScheduler([]*scheduleUri{
		{schedule: "not a cron", uri: "bad", callback: func() {}},
		{schedule: "@every 1s", uri: "good", callback: func() {
			select {
			case called <- struct{}{}:
			default:
			}
		}},
	})
	if s == nil {
		t.Fatal("an invalid cron should not disable the valid ones")
	}
	defer s.Close()
	if n := len(s.c.Entries()); n != 1 {
		t.Errorf("%d cron entries, want 1", n)
	}
	s.Start()
	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Error("the valid schedule never ran")
	}
}
