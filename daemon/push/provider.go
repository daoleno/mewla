package push

import (
	"fmt"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
)

func providerMessage(n watcher.ProviderNotice, r registration) Message {
	zone, err := time.LoadLocation(r.zone)
	if err != nil || r.zone == "" {
		zone = time.Local
	}
	name := n.Provider
	if name != "" {
		name = strings.ToUpper(name[:1]) + name[1:]
	}
	when := func(t time.Time) string { return t.In(zone).Format("01/02 15:04") }
	title, body, priority := name+" stopped answering", "Work paused at "+when(n.Since)+".", "high"
	if r.chinese() {
		title, body = name+" 无法响应", "任务自 "+when(n.Since)+" 起暂停。"
		switch {
		case !n.Ended.IsZero():
			title, body, priority = name+" 已恢复", "已于 "+when(n.Ended)+" 恢复响应，暂停的任务将继续。", "default"
		case !n.Until.IsZero():
			body += "预计限流至 " + when(n.Until) + "，可切换供应商。"
		case n.Account:
			body += "请检查账号登录或额度，或切换供应商。"
		default:
			body += "点按查看或切换供应商。"
		}
	} else {
		switch {
		case !n.Ended.IsZero():
			title, body, priority = name+" is back", "Answered at "+when(n.Ended)+". Paused work can continue.", "default"
		case !n.Until.IsZero():
			body += fmt.Sprintf(" Rate limited until %s. Tap to switch providers.", when(n.Until))
		case n.Account:
			body += " Check sign-in or billing, or switch providers."
		default:
			body += " Tap to check or switch providers."
		}
	}
	return Message{Title: title, Body: body, Priority: priority, Data: map[string]string{"screen": "providers", "server_id": r.serverRef}, CollapseID: collapseKey(r.serverRef + "/provider/" + n.Provider)}
}

func (c *Client) NotifyProvider(n watcher.ProviderNotice) error {
	return c.dispatch(KindProvider, func(r registration) Message { return providerMessage(n, r) })
}
