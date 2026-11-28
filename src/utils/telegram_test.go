package utils

import "testing"

func TestParsePrivateMessageLink(t *testing.T) {
	tests := []struct {
		name      string
		url       string
		wantChat  int64
		wantMsgID int32
	}{
		{"https", "https://t.me/c/3823104382/121", -1003823104382, 121},
		{"http", "http://t.me/c/3823104382/121", -1003823104382, 121},
		{"query", "https://t.me/c/3823104382/121?single&t=30", -1003823104382, 121},
		{"trailing slash", "https://t.me/c/3823104382/121/", -1003823104382, 121},
		{"padded", "  https://t.me/c/3823104382/121  ", -1003823104382, 121},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePrivateMessageLink(tt.url)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.ChatID != tt.wantChat || got.MessageID != tt.wantMsgID {
				t.Errorf("got chat=%d msg=%d, want chat=%d msg=%d", got.ChatID, got.MessageID, tt.wantChat, tt.wantMsgID)
			}
		})
	}
}

func TestParsePrivateMessageLinkInvalid(t *testing.T) {
	urls := []string{
		"",
		"https://t.me/somechannel/121",
		"https://t.me/c/3823104382",
		"https://t.me/c/notanumber/121",
		"https://t.me/c/3823104382/notanumber",
		"https://t.me/c/0/121",
		"https://t.me/c/3823104382/0",
	}

	for _, url := range urls {
		if _, err := ParsePrivateMessageLink(url); err == nil {
			t.Errorf("expected error for %q", url)
		}
	}
}
