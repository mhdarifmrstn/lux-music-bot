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
	"ashokshau/tgmusic/src/utils"
	"ashokshau/tgmusic/src/vc"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	td "github.com/AshokShau/gotdbot"
	tg "github.com/amarnathcjd/gogram/telegram"
)

// handlePrivateLinkPlay plays media from a private t.me/c/<chat>/<message>
// link. The bot cannot access private chats it is not a member of, so the
// message is fetched and downloaded through an assistant userbot account. The
// requester must also be a member of that private chat.
func handlePrivateLinkPlay(c *td.Client, m *td.Message, chatID int64, link string, parsed *utils.PrivateMessageLink, isVideo, force bool) error {
	requesterID := m.SenderID()
	if requesterID <= 0 {
		_, err := m.ReplyText(c, "❌ Anonymous admins cannot play media from private chats.", nil)
		return err
	}

	assistant := privateLinkAssistant(chatID, parsed.ChatID)
	if assistant == nil {
		_, err := m.ReplyText(c, "❌ No assistant has access to that private chat.", nil)
		return err
	}

	if err := checkPrivateLinkAccess(assistant, parsed.ChatID, requesterID); err != nil {
		_, err = m.ReplyText(c, "❌ You don't have access to that private chat.", nil)
		return err
	}

	updater, err := m.ReplyText(c, "🔍 Downloading from private chat...", nil)
	if err != nil {
		c.Logger.Warn("failed to send message", "error", err)
		return td.EndGroups
	}

	msgs, err := assistant.App.GetMessages(parsed.ChatID, &tg.SearchOption{IDs: parsed.MessageID})
	if err != nil || len(msgs) == 0 {
		c.Logger.Warn("failed to fetch private message", "error", err, "chat_id", parsed.ChatID, "message_id", parsed.MessageID)
		_, _ = updater.EditText(c, "❌ That message is not available.", nil)
		return td.EndGroups
	}
	msg := &msgs[0]

	doc, name, mediaIsVideo, err := privateLinkDocument(msg)
	if err != nil {
		_, _ = updater.EditText(c, fmt.Sprintf("❌ %s", err.Error()), nil)
		return td.EndGroups
	}

	if doc.Size > config.MaxFileSize {
		_, _ = updater.EditText(c, fmt.Sprintf("File too large. Max size: %d MB.", config.MaxFileSize/(1024*1024)), nil)
		return td.EndGroups
	}

	trackID := fmt.Sprintf("tg:%d:%d", parsed.ChatID, parsed.MessageID)
	if _track := cache.ChatCache.GetTrackIfExists(chatID, trackID); _track != nil {
		_, err = updater.EditText(c, "Track already in queue or playing.", nil)
		return err
	}

	if err = os.MkdirAll(config.DownloadsDir, 0755); err != nil {
		_, _ = updater.EditText(c, fmt.Sprintf("Download failed: %s", err.Error()), nil)
		return td.EndGroups
	}

	fileName := filepath.Join(config.DownloadsDir, fmt.Sprintf("private_%d_%d_%d%s", parsed.ChatID, parsed.MessageID, time.Now().UnixNano(), privateLinkExtension(doc, mediaIsVideo)))
	filePath, err := msg.Download(&tg.DownloadOptions{FileName: fileName})
	if err != nil {
		_, _ = updater.EditText(c, fmt.Sprintf("Download failed: %s", err.Error()), nil)
		return td.EndGroups
	}

	track := utils.MusicTrack{
		Id:       trackID,
		Title:    name,
		Url:      link,
		Duration: utils.GetMediaDuration(filePath),
		Platform: utils.Telegram,
	}

	return handleSingleTrack(c, m, updater, track, filePath, chatID, isVideo, force)
}

// privateLinkAssistant returns the chat's assigned assistant if it can reach
// the private chat, otherwise the first connected assistant that can. This
// supports setups where only one specific assistant is a member of it.
func privateLinkAssistant(chatID, targetChatID int64) *vc.Assistant {
	assistant, _, err := vc.Calls.GetGroupAssistant(chatID)
	if err == nil && assistantCanAccess(assistant, targetChatID) {
		return assistant
	}

	for _, candidate := range vc.Calls.Assistants() {
		if candidate != assistant && assistantCanAccess(candidate, targetChatID) {
			return candidate
		}
	}
	return nil
}

func assistantCanAccess(a *vc.Assistant, chatID int64) bool {
	if a == nil || a.App == nil || !a.App.IsConnected() {
		return false
	}
	peer, err := a.App.ResolvePeer(chatID)
	if err != nil {
		return false
	}
	_, ok := peer.(*tg.InputPeerChannel)
	return ok
}

// checkPrivateLinkAccess verifies that the requester is an active member of
// the private chat the link points to.
func checkPrivateLinkAccess(a *vc.Assistant, chatID, requesterID int64) error {
	participant, err := a.App.GetChatMember(chatID, requesterID)
	if err != nil || participant == nil {
		return fmt.Errorf("user %d is not a member of chat %d", requesterID, chatID)
	}
	switch participant.Status {
	case tg.Restricted, tg.Left, tg.Kicked:
		return fmt.Errorf("user %d is not an active member of chat %d", requesterID, chatID)
	}
	return nil
}

// privateLinkDocument extracts the playable document from a private message.
func privateLinkDocument(msg *tg.NewMessage) (*tg.DocumentObj, string, bool, error) {
	media, ok := msg.Media().(*tg.MessageMediaDocument)
	if !ok || media == nil || media.Document == nil {
		return nil, "", false, fmt.Errorf("that message has no playable media")
	}
	doc, ok := media.Document.(*tg.DocumentObj)
	if !ok {
		return nil, "", false, fmt.Errorf("that message has no playable media")
	}

	mime := strings.ToLower(doc.MimeType)
	isAudio := strings.HasPrefix(mime, "audio/")
	isVideo := strings.HasPrefix(mime, "video/") || media.Video
	if !isAudio && !isVideo {
		return nil, "", false, fmt.Errorf("that message has no playable media")
	}

	name := tg.GetFileName(doc, isVideo)
	if ext := filepath.Ext(name); ext != "" {
		name = strings.TrimSuffix(name, ext)
	}
	for _, attr := range doc.Attributes {
		if audio, ok := attr.(*tg.DocumentAttributeAudio); ok && audio.Title != "" {
			name = audio.Title
			break
		}
	}

	return doc, name, isVideo, nil
}

func privateLinkExtension(doc *tg.DocumentObj, isVideo bool) string {
	ext := filepath.Ext(tg.GetFileName(doc, isVideo))
	if ext != "" {
		return ext
	}
	if isVideo {
		return ".mp4"
	}
	return ".mp3"
}
