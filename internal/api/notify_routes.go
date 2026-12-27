package api

import (
	"slices"
	"strings"

	"resolvarr/internal/core"
	"resolvarr/internal/core/agents"
)

// notify_routes.go: which of an agent's chosen actions go where. An
// agent that sends every action has one destination, its main channel.
// An agent with chosen actions sends each to the main channel or, on
// Discord, to the action's own webhook when it has one.

// agentDestination is one channel of an agent and the actions sent
// there. A nil functions list means every action.
type agentDestination struct {
	route     agents.Route
	functions []string
}

// agentDestinations splits an agent's actions by channel, main channel
// first, then the other channels in the agent's order. Actions that
// share a webhook share a destination, so they still arrive as one
// message.
func agentDestinations(a core.NotificationAgent) []agentDestination {
	if len(a.Functions) == 0 {
		return []agentDestination{{route: agents.RouteDefault}}
	}
	main := agentDestination{route: agents.RouteDefault}
	var others []agentDestination
	byWebhook := map[string]int{}
	for _, fn := range a.Functions {
		webhook := actionWebhook(a, fn)
		if webhook == "" {
			main.functions = append(main.functions, fn)
			continue
		}
		if i, ok := byWebhook[webhook]; ok {
			others[i].functions = append(others[i].functions, fn)
			continue
		}
		byWebhook[webhook] = len(others)
		others = append(others, agentDestination{route: agents.ActionRoute(fn), functions: []string{fn}})
	}
	var out []agentDestination
	if len(main.functions) > 0 {
		out = append(out, main)
	}
	return append(out, others...)
}

// agentSends reports whether an agent sends messages for one action.
func agentSends(a core.NotificationAgent, fn string) bool {
	return len(a.Functions) == 0 || slices.Contains(a.Functions, fn)
}

// agentRoute is the route for one action's message to an agent.
func agentRoute(a core.NotificationAgent, fn string) agents.Route {
	if actionWebhook(a, fn) != "" {
		return agents.ActionRoute(fn)
	}
	return agents.RouteDefault
}

// actionWebhook is the action's own Discord webhook, "" when it uses
// the main one (also when the user typed the main webhook again).
func actionWebhook(a core.NotificationAgent, fn string) string {
	if a.Type != "discord" || len(a.Functions) == 0 {
		return ""
	}
	webhook := strings.TrimSpace(a.Config.DiscordActionWebhooks[fn])
	if webhook == strings.TrimSpace(a.Config.DiscordWebhook) {
		return ""
	}
	return webhook
}
