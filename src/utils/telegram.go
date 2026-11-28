/*
 * TgMusicBot - Telegram Music Bot
 *  Copyright (c) 2025-2026 Ashok Shau
 *
 *  Licensed under GNU GPL v3
 *  See https://github.com/AshokShau/TgMusicBot
 */

package utils

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"

	td "github.com/AshokShau/gotdbot"
)

var (
	publicRe  = regexp.MustCompile(`^https?://t\.me/([a-zA-Z0-9_]{4,})/(\d+)$`)
	privateRe = regexp.MustCompile(`^https?://t\.me/c/(\d+)/(\d+)$`)
)

// PrivateMessageLink identifies a message in a private Telegram chat.
type PrivateMessageLink struct {
	ChatID    int64
	MessageID int32
}

// ParsePrivateMessageLink parses a t.me/c/<chat>/<message> URL into the chat
// and message IDs used by MTProto clients. The returned chat ID uses the
// -100<channel> form.
func ParsePrivateMessageLink(raw string) (*PrivateMessageLink, error) {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimSuffix(raw, "/")

	m := privateRe.FindStringSubmatch(raw)
	if m == nil {
		return nil, errors.New("not a private Telegram message URL")
	}

	channelID, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || channelID <= 0 {
		return nil, fmt.Errorf("invalid chat ID in private URL: %q", m[1])
	}
	messageID, err := strconv.ParseInt(m[2], 10, 32)
	if err != nil || messageID <= 0 {
		return nil, fmt.Errorf("invalid message ID in private URL: %q", m[2])
	}

	return &PrivateMessageLink{
		ChatID:    -1000000000000 - channelID,
		MessageID: int32(messageID),
	}, nil
}

// GetMessage retrieves a Telegram message by its URL.
func GetMessage(client *td.Client, url string) (*td.Message, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil, errors.New("url must not be empty")
	}

	link, err := buildMessageLink(url)
	if err != nil {
		return nil, err
	}

	return resolveMessage(client, link)
}

// buildMessageLink parses a Telegram message URL and returns a canonical t.me link.
func buildMessageLink(url string) (string, error) {
	if m := publicRe.FindStringSubmatch(url); m != nil {
		msgID, err := strconv.Atoi(m[2])
		if err != nil {
			return "", fmt.Errorf("invalid message ID in URL: %w", err)
		}
		return fmt.Sprintf("https://t.me/%s/%d", m[1], msgID), nil
	}

	if m := privateRe.FindStringSubmatch(url); m != nil {
		chatID, err1 := strconv.ParseInt(m[1], 10, 64)
		msgID, err2 := strconv.Atoi(m[2])
		if err1 != nil || err2 != nil {
			return "", fmt.Errorf("invalid chat/message ID in private URL: %v %v", err1, err2)
		}
		return fmt.Sprintf("https://t.me/c/%d/%d", chatID, msgID), nil
	}

	return "", errors.New("invalid Telegram message URL")
}

// resolveMessage fetches a message using its canonical t.me link.
func resolveMessage(client *td.Client, link string) (*td.Message, error) {
	info, err := client.GetMessageLinkInfo(link)
	if err != nil {
		slog.Info("failed to get message link info", "link", link, "error", err)
		return nil, fmt.Errorf("get message link info: %w", err)
	}

	if info.Message != nil {
		return info.Message, nil
	}
	return nil, fmt.Errorf("failed to get message link info")
}
