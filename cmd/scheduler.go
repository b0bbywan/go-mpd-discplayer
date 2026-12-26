package cmd

import (
	"log"

	"github.com/robfig/cron/v3"

	"github.com/b0bbywan/go-mpd-discplayer/notifications"
	"github.com/b0bbywan/go-mpd-discplayer/player"
)

type scheduler struct {
	c        *cron.Cron
	schedule []*scheduleUri
}

type scheduleUri struct {
	schedule string
	uri      string
	callback func()
	jobId    cron.EntryID
}

// newScheduler returns nil without schedulers: its methods then do nothing.
func newScheduler(schedulers []*scheduleUri) *scheduler {
	if len(schedulers) == 0 {
		return nil
	}

	c := cron.New()
	for _, v := range schedulers {
		jobId, err := c.AddFunc(v.schedule, v.callback)
		if err != nil {
			log.Printf("Failed to add %s cron, check syntax: %v", v.schedule, err)
		}
		v.jobId = jobId
		log.Printf("Added schedule: cron='%s' uri='%s'", v.schedule, v.uri)
	}
	s := &scheduler{
		c:        c,
		schedule: schedulers,
	}
	return s
}

func (s *scheduler) Start() {
	if s != nil {
		s.c.Start()
	}
}

func (s *scheduler) Close() {
	if s != nil {
		s.c.Stop()
		s.c = nil
		s.schedule = nil
	}
}

func newSchedulerUris(p *player.Player, schedules map[string]string) []*scheduleUri {
	var schedulers []*scheduleUri
	for k, v := range schedules {
		schedulers = append(schedulers, newSchedulerUri(p, k, v))
	}
	return schedulers
}

func newSchedulerUri(p *player.Player, schedule, uri string) *scheduleUri {
	callback := func() {
		p.NotifyEvent(notifications.EventAdd)
		if err := p.PlayStream(uri); err != nil {
			p.NotifyEvent(notifications.EventError)
			log.Printf("[scheduler] %v", err)
		}
	}
	return &scheduleUri{
		schedule: schedule,
		uri:      uri,
		callback: callback,
	}
}
