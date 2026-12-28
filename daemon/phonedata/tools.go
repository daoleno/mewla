package phonedata

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Tool is one thing an agent may ask about a kind.
type Tool struct {
	Kind        string
	Name        string
	Description string
	InputSchema json.RawMessage
	// Read: it changes nothing on the phone.
	Read bool
	// budget bounds the whole call when CallBudget is not enough.
	budget time.Duration
	run    func(m *Manager, ctx context.Context, args map[string]any) (any, error)
}

// tools holds each kind's tools, by kind.
var tools map[string][]Tool

func init() {
	tools = map[string][]Tool{
		KindContacts: contactsTools(), KindSMS: smsTools(), KindCallLog: callLogTools(),
		KindCalendar: calendarTools(), KindHealth: {healthTool()}, KindLocation: locationTools(),
		KindPhotos: photosTools(), KindFiles: filesTools(),
		KindNotifications: notificationsTools(), KindAppUse: appUseTools(), KindApps: appsTools(),
		KindCalling: callingTools(), KindAudio: audioTools(), KindCamera: cameraTools(), KindMicrophone: microphoneTools(),
		KindNowPlaying: nowPlayingTools(), KindAlarms: alarmsTools(), KindQuiet: quietTools(), KindDevices: devicesTools(),
		KindStatus: statusTools(), KindScreen: screenTools(),
	}
}

// Tools returns the tools of the kinds named, in the order given.
func Tools(kinds []string) []Tool {
	var list []Tool
	for _, kind := range kinds {
		list = append(list, tools[kind]...)
	}
	return list
}

// callBudget bounds a whole call: the phone may have to be woken first.
const callBudget = wakeWait + answerWait + 5*time.Second

// AllKinds are the kinds this computer knows, in the page's order.
func AllKinds() []string {
	return []string{
		KindContacts, KindSMS, KindCallLog, KindCalling, KindCalendar, KindHealth, KindLocation,
		KindPhotos, KindFiles, KindAudio, KindCamera, KindMicrophone,
		KindNotifications, KindAppUse, KindApps, KindNowPlaying, KindAlarms, KindQuiet, KindDevices, KindStatus, KindScreen,
	}
}

// KindName is what the person's page calls a kind.
func KindName(kind string) string {
	switch kind {
	case KindSMS:
		return "SMS"
	case KindCallLog:
		return "Call log"
	case KindAppUse:
		return "App use"
	case KindApps:
		return "Installed apps"
	case KindCalling:
		return "Calls"
	case KindNowPlaying:
		return "Now playing"
	case KindQuiet:
		return "Do Not Disturb"
	case KindDevices:
		return "Nearby devices"
	case KindStatus:
		return "Phone status"
	case KindScreen:
		return "Screen settings"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

func find(name string) (Tool, bool) {
	for _, list := range tools {
		for _, t := range list {
			if t.Name == name {
				return t, true
			}
		}
	}
	return Tool{}, false
}

// Budget is how long one call of a tool may take.
func Budget(name string) time.Duration {
	if t, ok := find(name); ok && t.budget > 0 {
		return t.budget
	}
	return callBudget
}

// Invoke runs one tool for an agent.
func (m *Manager) Invoke(ctx context.Context, name string, args map[string]any) ([]byte, error) {
	t, ok := find(name)
	if !ok {
		return nil, fmt.Errorf("no tool %q for phone data", name)
	}
	ctx, cancel := context.WithTimeout(ctx, max(t.budget, m.opts.WakeWait+m.opts.AnswerWait+5*time.Second))
	defer cancel()
	out, err := t.run(m, ctx, args)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}
