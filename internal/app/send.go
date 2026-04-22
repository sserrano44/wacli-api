package app

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/steipete/wacli/internal/store"
	"github.com/steipete/wacli/internal/wa"
	waProto "go.mau.fi/whatsmeow/binary/proto"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// SendResult is returned by SendText and SendFile; callers display the
// message ID and timestamp, and ignore MediaMeta when sending text.
type SendResult struct {
	MessageID string
	Chat      types.JID
	Timestamp time.Time
	MediaMeta map[string]string
}

// SendText delivers a plain-text message and persists the locally-visible
// record in the store. Caller must have already ensured the app is authed
// and connected (so send errors surface without a QR attempt).
func (a *App) SendText(ctx context.Context, to types.JID, text string) (SendResult, error) {
	if err := a.EnsureAuthed(); err != nil {
		return SendResult{}, err
	}
	if err := a.Connect(ctx, false, nil); err != nil {
		return SendResult{}, err
	}

	msgID, err := a.wa.SendText(ctx, to, text)
	if err != nil {
		return SendResult{}, err
	}

	now := time.Now().UTC()
	chatName := a.wa.ResolveChatName(ctx, to, "")
	kind := chatKind(to)
	_ = a.db.UpsertChat(to.String(), kind, chatName, now)
	_ = a.db.UpsertMessage(store.UpsertMessageParams{
		ChatJID:    to.String(),
		ChatName:   chatName,
		MsgID:      string(msgID),
		SenderJID:  "",
		SenderName: "me",
		Timestamp:  now,
		FromMe:     true,
		Text:       text,
	})

	return SendResult{
		MessageID: string(msgID),
		Chat:      to,
		Timestamp: now,
	}, nil
}

// SendFile uploads arbitrary bytes and delivers them as the matching
// media type (image / video / audio / document). A filename is required —
// callers should pass something stable like the original filename or a
// meaningful default.
func (a *App) SendFile(ctx context.Context, to types.JID, data []byte, filename, caption, mimeOverride string) (SendResult, error) {
	if err := a.EnsureAuthed(); err != nil {
		return SendResult{}, err
	}
	if err := a.Connect(ctx, false, nil); err != nil {
		return SendResult{}, err
	}
	if len(data) == 0 {
		return SendResult{}, fmt.Errorf("empty file")
	}

	name := strings.TrimSpace(filename)
	if name == "" {
		name = "file.bin"
	}
	mimeType := strings.TrimSpace(mimeOverride)
	if mimeType == "" {
		mimeType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	}
	if mimeType == "" {
		sniff := data
		if len(sniff) > 512 {
			sniff = sniff[:512]
		}
		mimeType = http.DetectContentType(sniff)
	}

	mediaType := "document"
	uploadType, _ := wa.MediaTypeFromString("document")
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		mediaType = "image"
		uploadType, _ = wa.MediaTypeFromString("image")
	case strings.HasPrefix(mimeType, "video/"):
		mediaType = "video"
		uploadType, _ = wa.MediaTypeFromString("video")
	case strings.HasPrefix(mimeType, "audio/"):
		mediaType = "audio"
		uploadType, _ = wa.MediaTypeFromString("audio")
	}

	up, err := a.wa.Upload(ctx, data, uploadType)
	if err != nil {
		return SendResult{}, err
	}

	now := time.Now().UTC()
	msg := &waProto.Message{}

	switch mediaType {
	case "image":
		msg.ImageMessage = &waProto.ImageMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(up.FileLength),
			Mimetype:      proto.String(mimeType),
			Caption:       proto.String(caption),
		}
	case "video":
		msg.VideoMessage = &waProto.VideoMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(up.FileLength),
			Mimetype:      proto.String(mimeType),
			Caption:       proto.String(caption),
		}
	case "audio":
		msg.AudioMessage = &waProto.AudioMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(up.FileLength),
			Mimetype:      proto.String(mimeType),
			PTT:           proto.Bool(false),
		}
	default:
		msg.DocumentMessage = &waProto.DocumentMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(up.FileLength),
			Mimetype:      proto.String(mimeType),
			FileName:      proto.String(name),
			Caption:       proto.String(caption),
			Title:         proto.String(name),
		}
	}

	id, err := a.wa.SendProtoMessage(ctx, to, msg)
	if err != nil {
		return SendResult{}, err
	}

	chatName := a.wa.ResolveChatName(ctx, to, "")
	_ = a.db.UpsertChat(to.String(), chatKind(to), chatName, now)
	_ = a.db.UpsertMessage(store.UpsertMessageParams{
		ChatJID:       to.String(),
		ChatName:      chatName,
		MsgID:         string(id),
		SenderJID:     "",
		SenderName:    "me",
		Timestamp:     now,
		FromMe:        true,
		Text:          caption,
		MediaType:     mediaType,
		MediaCaption:  caption,
		Filename:      name,
		MimeType:      mimeType,
		DirectPath:    up.DirectPath,
		MediaKey:      up.MediaKey,
		FileSHA256:    up.FileSHA256,
		FileEncSHA256: up.FileEncSHA256,
		FileLength:    up.FileLength,
	})

	return SendResult{
		MessageID: string(id),
		Chat:      to,
		Timestamp: now,
		MediaMeta: map[string]string{
			"name":      name,
			"mime_type": mimeType,
			"media":     mediaType,
		},
	}, nil
}
