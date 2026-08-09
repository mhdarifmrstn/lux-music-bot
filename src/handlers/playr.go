/*
 * TgMusicBot - Telegram Music Bot
 *  Copyright (c) 2025-2026 Ashok Shau
 *
 *  Licensed under GNU GPL v3
 *  See https://github.com/AshokShau/TgMusicBot
 */

package handlers

import (
	"ashokshau/tgmusic/config"
	"ashokshau/tgmusic/src/core"
	"ashokshau/tgmusic/src/core/cache"
	"ashokshau/tgmusic/src/vc"
	"fmt"
	"html"
	"log/slog"
	"strings"

	td "github.com/AshokShau/gotdbot"
	tg "github.com/amarnathcjd/gogram/telegram"
)

const maxQueueTracks = 10

// rPlayHandler handles the /playr command. It plays the replied-to audio file,
// scans the chat history below that audio for more audio files and queues them,
// then activates batch mode for subsequent audio messages.
func rPlayHandler(c *td.Client, m *td.Message) error {
	if !playMode(c, m) {
		return td.EndGroups
	}

	chatID := m.ChatId

	if cache.ChatCache.GetQueueLength(chatID) > maxQueueTracks {
		_, _ = m.ReplyText(c, "Queue is full (max 10 tracks). Use /end to clear.", nil)
		return td.EndGroups
	}

	if m.ReplyToMessageID() == 0 {
		_, _ = m.ReplyText(c, "<b>Usage:</b>\n/playr — reply to an audio file to play it.\n\nAudio files below it are queued automatically, and you can also send more afterwards.", nil)
		return td.EndGroups
	}

	rMsg, err := m.GetRepliedMessage(c)
	if err != nil {
		_, _ = m.ReplyText(c, "Invalid reply message.", nil)
		return td.EndGroups
	}

	if !isAudioMedia(rMsg) {
		_, _ = m.ReplyText(c, "Please reply to an <b>audio file</b>.", nil)
		return td.EndGroups
	}

	updater, err := m.ReplyText(c, "🔍 Searching and downloading...", nil)
	if err != nil {
		c.Logger.Warn("failed to send message", "error", err)
		return td.EndGroups
	}

	if err := handleMedia(c, m, updater, rMsg, chatID, false, false); err != nil {
		c.Logger.Warn("handleMedia failed", "error", err)
		return err
	}

	addedBelow := scanAudioBelow(c, chatID, rMsg.Id)

	if config.PlayrBatch > 0 {
		trackIDs := make([]string, 0, len(addedBelow))
		for _, t := range addedBelow {
			trackIDs = append(trackIDs, t.TrackID)
		}

		cache.SetPlayrState(chatID, cache.PlayrState{
			UserID:    m.SenderID(),
			Remaining: config.PlayrBatch,
			Total:     config.PlayrBatch,
			TrackIDs:  trackIDs,
		})
	}

	var sb strings.Builder
	sb.WriteString("✅ <b>Playing replied audio.</b>")
	if len(addedBelow) > 0 {
		sb.WriteString("\n\n📥 <b>Added to queue from below:</b>\n<blockquote expandable>")
		for i, track := range addedBelow {
			fmt.Fprintf(&sb, "\n<b>%d.</b> %s", i+1, html.EscapeString(track.Name))
		}
		sb.WriteString("\n</blockquote>")
	}
	if config.PlayrBatch > 0 {
		fmt.Fprintf(&sb, "\n\n🎵 <b>Batch mode active:</b> send up to <b>%d</b> more audio files and they'll be added to the queue automatically.", config.PlayrBatch)
	}

	editOpts := &td.EditTextMessageOpts{ParseMode: "HTML"}
	if len(addedBelow) > 0 || config.PlayrBatch > 0 {
		editOpts.ReplyMarkup = core.PlayrCancelMarkup()
	}
	_, _ = updater.EditText(c, sb.String(), editOpts)

	return nil
}

// scannedTrack is an audio file found below the replied audio and queued by /playr.
type scannedTrack struct {
	Name    string
	TrackID string
}

// maxHistoryScan is the number of messages scanned below the replied audio.
const (
	maxHistoryScan  = 15
	maxHistoryPages = 5
)

// scanAudioBelow fetches the chat history below the replied audio message and
// queues audio files found there. getChatHistory is not available to bots, so
// the history is fetched via the assistant (user) account, which returns the
// server-side message IDs. Those are converted to TDLib IDs (server ID shifted
// left by 20 bits) to fetch the message contents with the bot. Only the
// consecutive run of audio files is queued: scanning stops at the first
// non-audio message. It returns the tracks that were queued, in chat order.
func scanAudioBelow(c *td.Client, chatID, fromMessageID int64) []scannedTrack {
	assistant, _, err := vc.Calls.GetGroupAssistant(chatID)
	if err != nil || assistant == nil || assistant.App == nil || !assistant.App.IsConnected() {
		c.Logger.Warn("assistant unavailable for /playr history scan", "chat_id", chatID, "error", err)
		return nil
	}

	serverFromID := int32(fromMessageID >> 20)

	var below []int32
	var offset int32
	for pages := 0; pages < maxHistoryPages; pages++ {
		history, err := assistant.App.GetHistory(chatID, &tg.HistoryOption{Limit: 100, Offset: offset, SleepThresholdMs: 20})
		if err != nil {
			c.Logger.Warn("assistant GetHistory failed", "error", err, "chat_id", chatID, "offset", offset)
			break
		}
		c.Logger.Info("assistant history page", "chat_id", chatID, "page", pages, "count", len(history), "offset", offset)
		if len(history) == 0 {
			break
		}
		reached := false
		for _, msg := range history {
			if msg.ID <= serverFromID {
				reached = true
				break
			}
			below = append(below, msg.ID)
		}
		if reached || len(history) < 100 {
			break
		}
		offset = history[len(history)-1].ID
	}

	c.Logger.Info("scanAudioBelow", "chat_id", chatID, "replied_id", fromMessageID, "server_id", serverFromID, "fetched_below", len(below))

	// Keep only the messages closest to the replied audio (the tail, newest first).
	if len(below) > maxHistoryScan {
		below = below[len(below)-maxHistoryScan:]
	}

	var added []scannedTrack
	for i := len(below) - 1; i >= 0; i-- {
		// TDLib message IDs are server message IDs shifted left by 20 bits.
		msg, err := c.GetMessage(chatID, int64(below[i])<<20)
		if err != nil {
			c.Logger.Warn("GetMessage failed", "error", err, "chat_id", chatID, "server_id", below[i])
			continue
		}
		if !isAudioMedia(msg) {
			c.Logger.Info("scanAudioBelow stop at non-audio", "chat_id", chatID, "msg_id", msg.Id)
			// Stop at the first non-audio message.
			break
		}
		c.Logger.Info("scanAudioBelow audio found", "chat_id", chatID, "msg_id", msg.Id)
		if cache.ChatCache.GetQueueLength(chatID) > maxQueueTracks {
			break
		}
		trackID := msg.RemoteFileID()
		if _track := cache.ChatCache.GetTrackIfExists(chatID, trackID); _track != nil {
			continue
		}

		updater, err := msg.ReplyText(c, "🔍 Adding to queue...", nil)
		if err != nil {
			continue
		}
		if err := handleMedia(c, msg, updater, msg, chatID, false, false); err != nil {
			c.Logger.Warn("handleMedia failed", "error", err)
			continue
		}

		name := fmt.Sprintf("Track %d", msg.Id)
		if track := cache.ChatCache.GetTrackIfExists(chatID, trackID); track != nil && track.Name != "" {
			name = track.Name
		}
		added = append(added, scannedTrack{Name: name, TrackID: trackID})
	}

	return added
}

// playrCancelHandler handles the cancel button on the /playr response. Only the
// requester can cancel; it removes the scanned tracks from the queue and stops
// the batch collection mode.
func playrCancelHandler(c *td.Client, cb *td.UpdateNewCallbackQuery) error {
	chatID := cb.ChatId

	state, ok := cache.GetPlayrState(chatID)
	if !ok {
		_ = cb.Answer(c, 0, false, "Batch mode is not active.", "")
		_, _ = cb.EditMessageText(c, "❌ Batch mode is not active.", &td.EditTextMessageOpts{ParseMode: "HTML"})
		return nil
	}

	if cb.SenderUserId != state.UserID {
		_ = cb.Answer(c, 0, true, "Only the requester can cancel.", "")
		return nil
	}

	cache.ClearPlayrState(chatID)
	removed := cache.ChatCache.RemoveTracksByIDs(chatID, state.TrackIDs)

	text := fmt.Sprintf("❌ <b>Batch mode cancelled.</b>")
	if removed > 0 {
		text = fmt.Sprintf("❌ <b>Batch mode cancelled.</b>\n\nRemoved <b>%d</b> track(s) from the queue.", removed)
	}

	_ = cb.Answer(c, 0, false, "Batch mode cancelled.", "")
	_, _ = cb.EditMessageText(c, text, &td.EditTextMessageOpts{ParseMode: "HTML"})
	return nil
}

// handlePlayrCollect watches for audio messages while a /playr batch session
// is active and adds them to the queue automatically.
func handlePlayrCollect(c *td.Client, update *td.UpdateNewMessage) error {
	m := update.Message
	if m == nil || m.IsOutgoing || m.Content == nil {
		return nil
	}

	chatID := m.ChatId
	state, ok := cache.GetPlayrState(chatID)
	if !ok {
		return nil
	}

	if m.SenderID() != state.UserID {
		return nil
	}

	if !isAudioMedia(m) {
		return nil
	}

	if cache.ChatCache.GetQueueLength(chatID) > maxQueueTracks {
		cache.ClearPlayrState(chatID)
		_, _ = m.ReplyText(c, "Queue is full (max 10 tracks). Batch mode stopped.", nil)
		return nil
	}

	if _track := cache.ChatCache.GetTrackIfExists(chatID, m.RemoteFileID()); _track != nil {
		_, _ = m.ReplyText(c, "This audio is already in the queue.", nil)
		return nil
	}

	state.Remaining--
	if state.Remaining <= 0 {
		cache.ClearPlayrState(chatID)
	} else {
		cache.SetPlayrState(chatID, state)
	}

	updater, err := m.ReplyText(c, "🔍 Adding to queue...", nil)
	if err != nil {
		c.Logger.Warn("failed to send message", "error", err)
		return nil
	}

	if err := handleMedia(c, m, updater, m, chatID, false, false); err != nil {
		c.Logger.Warn("handleMedia failed", "error", err)
		return nil
	}

	if state.Remaining <= 0 {
		slog.Info("Batch mode complete", "chat_id", chatID)
		_, _ = updater.EditText(c, fmt.Sprintf(
			"✅ <b>Batch complete.</b> All %d audio files have been added to the queue.",
			state.Total,
		), &td.EditTextMessageOpts{ParseMode: "HTML"})
	}

	return nil
}
