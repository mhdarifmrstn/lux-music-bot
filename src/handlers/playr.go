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
	"ashokshau/tgmusic/src/core/cache"
	"fmt"
	"html"
	"log/slog"
	"strings"

	td "github.com/AshokShau/gotdbot"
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
		cache.SetPlayrState(chatID, cache.PlayrState{
			UserID:    m.SenderID(),
			Remaining: config.PlayrBatch,
			Total:     config.PlayrBatch,
		})
	}

	var sb strings.Builder
	sb.WriteString("✅ <b>Playing replied audio.</b>")
	if len(addedBelow) > 0 {
		sb.WriteString("\n\n📥 <b>Added to queue from below:</b>\n<blockquote expandable>")
		for i, name := range addedBelow {
			fmt.Fprintf(&sb, "\n<b>%d.</b> %s", i+1, html.EscapeString(name))
		}
		sb.WriteString("\n</blockquote>")
	}
	if config.PlayrBatch > 0 {
		fmt.Fprintf(&sb, "\n\n🎵 <b>Batch mode active:</b> send up to <b>%d</b> more audio files and they'll be added to the queue automatically.", config.PlayrBatch)
	}

	_, _ = updater.EditText(c, sb.String(), &td.EditTextMessageOpts{ParseMode: "HTML"})

	return nil
}

// maxHistoryScan is the number of messages scanned below the replied audio.
const maxHistoryScan = 15

// scanAudioBelow fetches the chat history right below the replied audio message
// and queues audio files found there. Only the consecutive run of audio files
// is queued: scanning stops at the first non-audio message. It returns the names
// of the tracks that were queued, in chat order.
func scanAudioBelow(c *td.Client, chatID, fromMessageID int64) []string {
	history, err := c.GetChatHistory(chatID, fromMessageID, maxHistoryScan+1, -maxHistoryScan, nil)
	if err != nil {
		c.Logger.Warn("GetChatHistory failed", "error", err)
		return nil
	}

	msgs := history.Messages
	var addedNames []string
	// GetChatHistory returns newest first, so walk backwards to queue in chat order.
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := &msgs[i]
		if msg.Id <= fromMessageID {
			// The replied audio itself, or anything older.
			continue
		}
		if !isAudioMedia(msg) {
			// Stop at the first non-audio message.
			break
		}
		if cache.ChatCache.GetQueueLength(chatID) > maxQueueTracks {
			break
		}
		if _track := cache.ChatCache.GetTrackIfExists(chatID, msg.RemoteFileID()); _track != nil {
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

		if track := cache.ChatCache.GetTrackIfExists(chatID, msg.RemoteFileID()); track != nil && track.Name != "" {
			addedNames = append(addedNames, track.Name)
		} else {
			addedNames = append(addedNames, fmt.Sprintf("Track %d", msg.Id))
		}
	}

	return addedNames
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
