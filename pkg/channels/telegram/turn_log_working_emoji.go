package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/logger"
)

// Working indicator: while a turn is in progress, the growing turn-log message
// closes with a "Working" line carrying a random custom emoji, and the thinking
// placeholder shows the same line instead of the legacy "Thinking…" text.
//
// The emoji source is configured under channels.telegram.settings.working_emoji:
//   - "set": a custom-emoji set name resolved via getStickerSet (fetched at
//     startup, retried lazily on failure),
//   - "ids": an explicit list of custom_emoji_id values (no API call).
//
// IDs take precedence. With neither configured the indicator degrades to
// plain "Working" text (footer) / legacy placeholder text.

type workingEmoji struct {
	ID  string // custom_emoji_id
	Alt string // unicode alternative text
}

// defaultWorkingAlt stands in when a pool entry has no unicode alternative.
const defaultWorkingAlt = "🖤"

// workingEmojiFetchRetryInterval throttles getStickerSet retries while the
// pool stays empty (a failing fetch must not hammer the API on every flush).
const workingEmojiFetchRetryInterval = 30 * time.Second

// workingEmojiState is the channel-level emoji pool. The pool is filled either
// synchronously from configured IDs or asynchronously from a sticker set.
type workingEmojiState struct {
	mu          sync.Mutex
	pool        []workingEmoji
	fetching    bool
	lastAttempt time.Time
}

// initWorkingEmojiPool seeds the pool from explicitly configured IDs (alt text
// degrades to the default). Returns true when IDs were configured.
func (c *TelegramChannel) initWorkingEmojiPool() bool {
	if c == nil || c.tgCfg == nil || len(c.tgCfg.WorkingEmoji.IDs) == 0 {
		return false
	}
	pool := make([]workingEmoji, 0, len(c.tgCfg.WorkingEmoji.IDs))
	for _, id := range c.tgCfg.WorkingEmoji.IDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		pool = append(pool, workingEmoji{ID: id, Alt: defaultWorkingAlt})
	}
	c.working.mu.Lock()
	c.working.pool = pool
	c.working.mu.Unlock()
	return len(pool) > 0
}

// workingEmojiConfigured reports whether any emoji source is configured.
func (c *TelegramChannel) workingEmojiConfigured() bool {
	if c == nil || c.tgCfg == nil {
		return false
	}
	return len(c.tgCfg.WorkingEmoji.IDs) > 0 || strings.TrimSpace(c.tgCfg.WorkingEmoji.Set) != ""
}

// pickWorkingEmoji returns a random entry from the pool (zero value when no
// pool is available). It also kicks an async set fetch when a set is
// configured but the pool is still empty, so the first renders are not lost.
func (c *TelegramChannel) pickWorkingEmoji() workingEmoji {
	if c == nil {
		return workingEmoji{}
	}
	c.ensureWorkingEmojiPool()
	c.working.mu.Lock()
	pool := c.working.pool
	c.working.mu.Unlock()
	if len(pool) == 0 {
		return workingEmoji{}
	}
	return pool[rand.Intn(len(pool))]
}

// ensureWorkingEmojiPool starts a throttled background getStickerSet fetch
// when a set is configured and the pool is still empty. Never blocks the
// caller: the fetch runs in its own goroutine and renders keep working with
// whatever pool is available.
func (c *TelegramChannel) ensureWorkingEmojiPool() {
	if c == nil || c.tgCfg == nil {
		return
	}
	setName := strings.TrimSpace(c.tgCfg.WorkingEmoji.Set)
	if setName == "" || len(c.tgCfg.WorkingEmoji.IDs) > 0 {
		return // IDs mode (seeded in the constructor) or nothing configured
	}
	c.working.mu.Lock()
	if len(c.working.pool) > 0 || c.working.fetching {
		c.working.mu.Unlock()
		return
	}
	if time.Since(c.working.lastAttempt) < workingEmojiFetchRetryInterval {
		c.working.mu.Unlock()
		return
	}
	c.working.fetching = true
	c.working.lastAttempt = time.Now()
	c.working.mu.Unlock()

	go func() {
		defer func() {
			c.working.mu.Lock()
			c.working.fetching = false
			c.working.mu.Unlock()
		}()
		pool, err := c.fetchWorkingEmojiSet(context.Background(), setName)
		if err != nil {
			logger.WarnCF("telegram", "working emoji set fetch failed, retrying later", map[string]any{
				"set":   setName,
				"error": err.Error(),
			})
			return
		}
		c.working.mu.Lock()
		c.working.pool = pool
		c.working.mu.Unlock()
		logger.InfoCF("telegram", "working emoji pool loaded", map[string]any{
			"set":   setName,
			"count": len(pool),
		})
	}()
}

// fetchWorkingEmojiSet resolves a custom-emoji set via the Bot API
// getStickerSet method (telego has no typed wrapper) and returns its members
// with custom emoji IDs and unicode alternatives.
func (c *TelegramChannel) fetchWorkingEmojiSet(ctx context.Context, setName string) ([]workingEmoji, error) {
	baseURL := "https://api.telegram.org"
	if c.tgCfg != nil {
		if b := strings.TrimRight(strings.TrimSpace(c.tgCfg.BaseURL), "/"); b != "" {
			baseURL = b
		}
	}
	client := &http.Client{}
	if c.tgCfg != nil && strings.TrimSpace(c.tgCfg.Proxy) != "" {
		if u, err := url.Parse(c.tgCfg.Proxy); err == nil {
			client.Transport = &http.Transport{Proxy: http.ProxyURL(u)}
		}
	} else {
		client.Transport = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	body, err := json.Marshal(map[string]string{"name": setName})
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/bot%s/getStickerSet", baseURL, c.bot.Token())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			Stickers []struct {
				CustomEmojiID string `json:"custom_emoji_id"`
				Emoji         string `json:"emoji"`
			} `json:"stickers"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode getStickerSet response: %w", err)
	}
	if !out.OK {
		return nil, fmt.Errorf("getStickerSet(%q): %s", setName, out.Description)
	}
	pool := make([]workingEmoji, 0, len(out.Result.Stickers))
	for _, s := range out.Result.Stickers {
		if s.CustomEmojiID == "" {
			continue
		}
		alt := s.Emoji
		if alt == "" {
			alt = defaultWorkingAlt
		}
		pool = append(pool, workingEmoji{ID: s.CustomEmojiID, Alt: alt})
	}
	if len(pool) == 0 {
		return nil, fmt.Errorf("getStickerSet(%q): no custom emoji members", setName)
	}
	return pool, nil
}

// workingStopButtonRich renders the stop button that replaces the "Working"
// indicator while a turn is in progress: a solo, left-aligned danger button row
// carrying a random custom emoji from the working pool plus the "Стоп" label.
// Pressing it routes "/stop" into the session the message belongs to (the
// command passthrough in handleCallbackQuery), so it cancels that session's
// active turn — including cron sessions. The button closes the log only while
// no final answer has arrived yet (turnLogHasFinal), so it disappears when the
// turn completes. When no custom emoji is available yet (pool still loading or
// fetch failed) it renders a text-only row so the tap-to-stop control stays
// always-on.
func workingStopButtonRich(e workingEmoji) string {
	if e.ID == "" {
		return `<tg-button-row align="left"><tg-button type="callback_data" data="/stop" style="danger">Стоп</tg-button></tg-button-row>`
	}
	alt := e.Alt
	if alt == "" {
		alt = defaultWorkingAlt
	}
	return fmt.Sprintf(
		`<tg-button-row align="left"><tg-button type="callback_data" data="/stop" style="danger"><tg-emoji emoji-id="%s">%s</tg-emoji> Стоп</tg-button></tg-button-row>`,
		e.ID, alt)
}

// workingFooterPlain renders the indicator without rich markdown: the unicode
// alternative stands in for the custom emoji. Empty when nothing is configured.
func workingFooterPlain(e workingEmoji) string {
	if e.ID == "" && e.Alt == "" {
		return ""
	}
	alt := e.Alt
	if alt == "" {
		alt = defaultWorkingAlt
	}
	return alt + " Working"
}

// reTgEmojiTag matches rich-markdown custom emoji tags.
var reTgEmojiTag = regexp.MustCompile(`(?s)<tg-emoji\s+emoji-id="[^"]*">(.*?)</tg-emoji>`)

// foldTgEmojiTags replaces <tg-emoji> tags with their alternative text so
// they never leak as literal markup into the legacy markdown/HTML paths.
func foldTgEmojiTags(text string) string {
	if !strings.Contains(text, "<tg-emoji") {
		return text
	}
	return reTgEmojiTag.ReplaceAllString(text, "$1")
}
