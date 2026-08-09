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
	"log/slog"

	td "github.com/AshokShau/gotdbot"
)

const maxQueueTracks = 10

// rPlayHandler handles the /playr command. It plays the replied-to audio file
// and activates batch mode: the next audio files sent by the same user are
// automatically added to the queue.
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
		_, _ = m.ReplyText(c, "<b>Usage:</b>\n/playr — reply to an audio file to play it.\n\nAfterwards, you can send more audio files and they'll be added to the queue automatically.", nil)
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

	if config.PlayrBatch <= 0 {
		return nil
	}

	cache.SetPlayrState(chatID, cache.PlayrState{
		UserID:    m.SenderID(),
		Remaining: config.PlayrBatch,
		Total:     config.PlayrBatch,
	})

	_, _ = updater.EditText(c, fmt.Sprintf(
		"✅ Playing replied audio.\n\n📥 <b>Batch mode active:</b> send up to <b>%d</b> more audio files here and they'll be added to the queue automatically.",
		config.PlayrBatch,
	), &td.EditTextMessageOpts{ParseMode: "HTML"})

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
