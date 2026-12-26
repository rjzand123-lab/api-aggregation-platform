// Package worker provides a database-independent, at-least-once task runner.
package worker

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Result struct {
	Summary string `json:"summary"`
	Count   int64  `json:"count,omitempty"`
	Alert   bool   `json:"alert,omitempty"`
}

type Task func(context.Context) (Result, error)
type Job struct {
	Code, Name, Group, Schedule       string
	Timeout, MaxAttempts, Concurrency int
	Backoff, MaxBackoff               int
	Dedupe, Overlap                   string
	Location                          *time.Location
	Execute                           Task
}
type Registry map[string]Job

var validCode = regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$")

func (r Registry) Register(j Job) {
	if _, ok := r[j.Code]; ok || !validCode.MatchString(j.Code) || j.Execute == nil {
		panic("invalid or duplicate job: " + j.Code)
	}
	if j.Timeout == 0 {
		j.Timeout = 60
	}
	if j.MaxAttempts == 0 {
		j.MaxAttempts = 3
	}
	if j.Concurrency == 0 {
		j.Concurrency = 1
	}
	if j.Backoff == 0 {
		j.Backoff = 30
	}
	if j.MaxBackoff == 0 {
		j.MaxBackoff = 1800
	}
	if j.Dedupe == "" {
		j.Dedupe = "slot"
	}
	if j.Overlap == "" {
		j.Overlap = "skip"
	}
	if j.Location == nil {
		j.Location = time.Local
	}
	if j.Timeout < 1 || j.MaxAttempts < 1 || j.Concurrency < 1 || j.Backoff < 1 || j.MaxBackoff < j.Backoff ||
		(j.Dedupe != "slot" && j.Dedupe != "day" && j.Dedupe != "none") || (j.Overlap != "skip" && j.Overlap != "queue") {
		panic("invalid worker policy: " + j.Code)
	}
	if _, err := j.Next(time.Now()); err != nil {
		panic(err)
	}
	r[j.Code] = j
}

// Next supports whole-second intervals and the hourly/daily five-field schedules used here.
// Walk absolute minutes across daylight-saving transitions. A missed interval is coalesced.
func (j Job) Next(now time.Time) (time.Time, error) {
	if j.Schedule == "" {
		return time.Time{}, nil
	}
	if v, ok := strings.CutPrefix(j.Schedule, "@every "); ok {
		d, err := time.ParseDuration(v)
		if err == nil && d >= time.Second && d%time.Second == 0 {
			return now.Add(d), nil
		}
	}
	f := strings.Fields(j.Schedule)
	if len(f) == 5 && strings.Join(f[2:], " ") == "* * *" {
		m, e := strconv.Atoi(f[0])
		hr, eh := strconv.Atoi(f[1])
		if e == nil && m >= 0 && m < 60 && (f[1] == "*" || eh == nil && hr >= 0 && hr < 24) {
			t := now.In(j.Location).Truncate(time.Minute)
			for range 60 * 50 {
				t = t.Add(time.Minute)
				if t.Minute() == m && (f[1] == "*" || t.Hour() == hr) {
					return t, nil
				}
			}
		}
	}
	return time.Time{}, errors.New("invalid worker schedule: " + j.Schedule)
}
func (j Job) Key(slot time.Time) string {
	switch j.Dedupe {
	case "day":
		return j.Code + ":day:" + slot.In(j.Location).Format(time.DateOnly)
	case "none":
		return fmt.Sprintf("%s:%016x", j.Code, rand.Uint64())
	default:
		return fmt.Sprintf("%s:slot:%d", j.Code, slot.Unix())
	}
}
func (j Job) Delay(attempt int) int {
	d := j.Backoff
	for i := 1; i < attempt && d < j.MaxBackoff; i++ {
		d = min(j.MaxBackoff, 2*d)
	}
	return min(j.MaxBackoff, max(1, int(float64(d)*(.8+rand.Float64()*.4)+.5)))
}
