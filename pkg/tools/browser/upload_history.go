package browser

// upload_history.go: which files a chat has handed to which field of which
// website while this Chrome runs (FR-001, M-150). A page often confirms nothing,
// and an agent then tends to hand the same file over again. Every repeat is
// refused once, so that it happens only when it is meant.

import (
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// repeatUploadCode is the reason of such a refusal in the audit log.
const repeatUploadCode = "handed_over_before"

// handOver is one file in one field of one website, for one chat.
type handOver struct {
	chat              TabOwner
	site, field, path string
	size, changed     int64
}

// uploadHistory says when each hand-over happened. A refusal takes its entry
// out, so the next equal call goes through. It lives in memory only and goes
// with its Chrome, not with the tabs of a chat.
type uploadHistory struct {
	mu     sync.Mutex
	handed map[handOver]time.Time
}

func (h *uploadHistory) forget() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handed = nil
}

// handOvers is the history as one call of a tool sees it. chat is the turn's own
// identity (turnScope.home), not the targeted tab or tab set. The file and field
// come from the tab the chat actually acts on; the history follows the chat
// when it switches tabs.
type handOvers struct {
	mgr  *BrowserManager
	chat TabOwner
	tool string
}

// keys names the files in the field on the element's website, which is the one
// in the address bar, also for a field in an embedded page. A field without a
// name is called by its locator, as in the result of the tool. A call without a
// chat has no keys, so it is neither checked nor remembered.
func (h handOvers) keys(el *foundElement, field string, files []uploadFile) (keys []handOver, site string) {
	if h.chat.IsZero() {
		return nil, ""
	}
	top := el.page
	for top.parent != nil {
		top = top.parent
	}
	site = top.address
	if u, err := url.Parse(site); err == nil && u.Host != "" {
		site = u.Scheme + "://" + u.Host
	}
	if field == "" {
		field = displayLocator(el.loc)
	}
	for _, f := range files {
		keys = append(keys, handOver{
			chat: h.chat, site: site, field: field,
			path: f.resolved, size: f.size, changed: f.changed.UnixNano(),
		})
	}
	return keys, site
}

func (h handOvers) now() time.Time {
	h.mgr.mu.Lock()
	defer h.mgr.mu.Unlock()
	return h.mgr.now()
}

// refusal returns M-150 for the files that this chat has handed to the field
// before, or nil. It takes their entries out, so that the next equal call goes
// through, and therefore names every one of them: an unnamed repeat would go out
// again without a warning.
func (h handOvers) refusal(el *foundElement, field string, files []uploadFile) *uploadRefusedError {
	keys, site := h.keys(el, field, files)
	now := h.now()
	history := &h.mgr.uploads
	history.mu.Lock()
	defer history.mu.Unlock()
	var repeated []string
	var latest time.Time
	for i, key := range keys {
		at, before := history.handed[key]
		if !before {
			continue
		}
		delete(history.handed, key)
		repeated = append(repeated, quoted(files[i].given))
		if at.After(latest) {
			latest = at
		}
	}
	if len(repeated) == 0 {
		return nil
	}
	return &uploadRefusedError{
		code: repeatUploadCode,
		text: h.tool + ": " + repeatedText(repeated, site, minutesAgo(now.Sub(latest))),
	}
}

// repeatedText is M-150 without the name of the tool. names are the repeated
// files in the order of the call, age is that of their latest hand-over.
func repeatedText(names []string, site, age string) string {
	last := len(names) - 1
	list, were, when, them, theFiles := names[last], "was", " "+age, "it", "the file"
	if last > 0 {
		list = strings.Join(names[:last], ", ") + " and " + names[last]
		were, when, them, theFiles = "were", ", most recently "+age, "them", "the files"
	}
	return fmt.Sprintf("%s %s already handed to %s%s, and the site may have received %s. No file was attached now. "+
		"Call again only if the person asked for %s again or the page shows that it rejected %s. "+
		"Otherwise tell the person that the site did not confirm %s.",
		list, were, site, when, them, them, theFiles, them)
}

func minutesAgo(d time.Duration) string {
	switch minutes := int(d / time.Minute); {
	case minutes < 1:
		return "less than a minute ago"
	case minutes == 1:
		return "1 minute ago"
	default:
		return fmt.Sprintf("%d minutes ago", minutes)
	}
}

// record remembers that the files go to the field now. Call it when they go
// out: the website may have them even if that call or the check after it fails.
func (h handOvers) record(el *foundElement, field string, files []uploadFile) {
	keys, _ := h.keys(el, field, files)
	now := h.now()
	history := &h.mgr.uploads
	history.mu.Lock()
	defer history.mu.Unlock()
	if history.handed == nil {
		history.handed = map[handOver]time.Time{}
	}
	for _, key := range keys {
		history.handed[key] = now
	}
}
