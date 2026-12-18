package provision

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"ahasva/internal/auth"
	"github.com/google/uuid"
)

type Execution struct {
	Name, ID, State, Run string
	Started              time.Time
}

func (e Execution) Active() bool {
	switch e.State {
	case "Succeeded", "Failed", "Stopped", "Degraded", "Canceled":
		return false
	}
	return true
}
func (a *Azure) Executions(p Profile) ([]Execution, error) {
	v, err := a.get(p.jobID()+"/executions", appAPI)
	if err != nil {
		return nil, err
	}
	var out []Execution
	for _, x := range array(v["value"]) {
		row := obj(x)
		s := props(row)
		start, _ := time.Parse(time.RFC3339, str(s["startTime"]))
		name := str(row["name"])
		if !safeCode.MatchString(name) {
			return nil, errors.New("invalid execution name")
		}
		e := Execution{Name: name, ID: str(row["id"]), State: str(s["status"]), Started: start}
		if e.ID == "" {
			e.ID = p.jobID() + "/executions/" + name
		}
		for _, c := range array(obj(s["template"])["containers"]) {
			for _, env := range array(obj(c)["env"]) {
				if obj(env)["name"] == "RUN_ID" {
					e.Run = str(obj(env)["value"])
				}
			}
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out, nil
}
func (a *Azure) Inspect(p Profile) (string, error) {
	if p.Recovery {
		return "", ownership
	}
	v, e := a.get(p.jobID(), appAPI)
	if e != nil {
		return "", e
	}
	p.Cron = Cron(v)
	if !p.matchesJob(v) {
		return "", ownership
	}
	return p.Cron, nil
}
func (a *Azure) Change(p Profile, c *auth.Credentials) error {
	_, e := a.Inspect(p)
	if e != nil {
		return e
	}
	config := object{"scheduleTriggerConfig": p.schedule()}
	if c != nil {
		if c.Subject != p.Subject {
			return ownership
		}
		config = object{"secrets": secret(*c)}
	}
	_, e = a.arm("PATCH", p.jobID(), appAPI, object{"properties": object{"configuration": config}})
	if e != nil {
		return e
	}
	if e = a.wait(5 * time.Second); e != nil {
		return e
	}
	_, e = a.poll(p.jobID(), appAPI, p.matchesJob)
	return e
}
func (a *Azure) Start(p Profile, mode string) (Execution, error) {
	var zero Execution
	cron, e := a.Inspect(p)
	if e != nil {
		return zero, e
	}
	if cron != p.Cron {
		return zero, errors.New("schedule drift; inspect schedule first")
	}
	old, e := a.Executions(p)
	if e != nil {
		return zero, e
	}
	seen := map[string]bool{}
	for _, x := range old {
		if x.Active() {
			return zero, fmt.Errorf("execution %q is still %q; overlap rejected", x.Name, x.State)
		}
		seen[x.Name] = true
	}
	run := uuid.NewString()
	response, e := a.arm("POST", p.jobID()+"/start", appAPI, p.template(mode, run))
	if e != nil {
		return zero, e
	}
	name := str(response["name"])
	if !strings.HasPrefix(name, p.Job()+"-") {
		name = ""
	}
	for n := 0; n < 60; n++ {
		rows, err := a.Executions(p)
		if err != nil {
			return zero, err
		}
		for _, x := range rows {
			if seen[x.Name] || x.State == "" || name != "" && name != x.Name || x.Run != "" && x.Run != run {
				continue
			}
			if name == "" && x.Run == "" {
				continue
			}
			x.Run = run
			fmt.Printf("Azure execution %q\nObserved state %q\nRun %s\n", x.ID, x.State, run)
			if !x.Active() && x.State != "Succeeded" {
				return x, errors.New("execution terminated unsuccessfully; check logs")
			}
			return x, nil
		}
		if e = a.wait(3 * time.Second); e != nil {
			return zero, e
		}
	}
	return zero, errors.New("cannot confirm the execution ID; check status before retrying")
}
func (a *Azure) Wait(p Profile, x Execution) (string, error) {
	end := time.Now().Add(time.Duration(p.Timeout+600) * time.Second)
	for time.Now().Before(end) {
		rows, e := a.Executions(p)
		if e != nil {
			return "", e
		}
		for _, row := range rows {
			if strings.EqualFold(row.Name, x.Name) && !row.Active() {
				return row.State, nil
			}
		}
		if e = a.wait(12 * time.Second); e != nil {
			return "", e
		}
	}
	return "", errors.New("execution observation timed out; use status")
}
