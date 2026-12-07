// Package notify sends push notifications when new events are discovered.
package notify

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"bucharest-events/internal/event"
)

// Ntfy posts notifications to an ntfy topic (https://ntfy.sh by default).
type Ntfy struct {
	BaseURL string // e.g. "https://ntfy.sh"
	Topic   string
	Client  *http.Client
}

// NewNtfy returns a notifier for the given topic on the public ntfy server.
func NewNtfy(topic string) *Ntfy {
	return &Ntfy{
		BaseURL: "https://ntfy.sh",
		Topic:   topic,
		Client:  &http.Client{Timeout: 15 * time.Second},
	}
}

// NotifyNew sends one message summarizing the new events. It does nothing
// when events is empty, so an unchanged run never produces a notification.
func (n *Ntfy) NotifyNew(ctx context.Context, events []event.Event) error {
	if len(events) == 0 {
		return nil
	}
	if n.Topic == "" {
		return fmt.Errorf("ntfy: topic is empty")
	}

	title := fmt.Sprintf("%d new Bucharest event(s)", len(events))
	var body strings.Builder
	for i, e := range events {
		if i == maxListed {
			fmt.Fprintf(&body, "…and %d more\n", len(events)-maxListed)
			break
		}
		fmt.Fprintf(&body, "• %s", e.Title)
		if !e.Start.IsZero() {
			fmt.Fprintf(&body, " (%s)", e.Start.Format("02 Jan"))
		}
		body.WriteString("\n")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(n.BaseURL, "/")+"/"+n.Topic, strings.NewReader(body.String()))
	if err != nil {
		return fmt.Errorf("ntfy: build request: %w", err)
	}
	req.Header.Set("Title", title)
	if len(events) == 1 && events[0].URL != "" {
		req.Header.Set("Click", events[0].URL)
	}

	resp, err := n.Client.Do(req)
	if err != nil {
		return fmt.Errorf("ntfy: post: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ntfy: status %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// maxListed caps how many event titles go into one notification body.
const maxListed = 10
