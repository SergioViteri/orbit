// Zacatrus patch (sistemas/orbit-parches in the Orquestador's repo): «Report spam» and «Not spam» teach the
// filter in front of Orbit.
//
// In front of our Orbit there is a filter (Postfix + rspamd, Orbit in relay mode) whose verdict files a message in
// Spam (zaca_relay_spam.go). Upstream's spam buttons only change the folder of a thread, so rspamd never hears
// what the people judged. With this patch a thread moved into Spam hands each message it received (not the ones
// sent from Orbit) to rspamd's controller, POST /learnspam with the raw message, and a thread moved out of Spam
// to the inbox or the archive does the same with POST /learnham.
//
// The controller comes from ZACA_RSPAMD_CONTROLLER_URL (http://rspamd:11334) and its password, sent in the
// Password field, from ZACA_RSPAMD_PASSWORD; without the URL nothing is sent and the buttons do what upstream's
// do. The variables are read at each move (cheap), so a test points them at a fake with t.Setenv. The lessons run
// in the background once the move is stored: a slow, failing or absent controller never holds or fails the move,
// it only leaves a log line. A message rspamd already learned is not an error.

package mailstore

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// zacaLesson is what the move of one thread teaches rspamd: the controller path, learnspam or learnham.
type zacaLesson struct {
	threadID string
	path     string
}

// zacaRspamdLesson is the lesson of moving thread threadID, now in folder, as change says: into Spam is spam; out
// of Spam to the inbox or the archive is ham; anything else (to Trash, a restore) teaches nothing.
func zacaRspamdLesson(threadID, folder string, change *ThreadChange) (zacaLesson, bool) {
	if change.Folder == nil {
		return zacaLesson{}, false
	}
	switch *change.Folder {
	case MailFolderSpam:
		if folder != "spam" {
			return zacaLesson{threadID, "learnspam"}, true
		}
	case MailFolderInbox, MailFolderArchive:
		if folder == "spam" {
			return zacaLesson{threadID, "learnham"}, true
		}
	}
	return zacaLesson{}, false
}

// zacaRspamd is rspamd's controller.
type zacaRspamd struct {
	url, password string
}

// zacaRspamdFromEnv is the controller named by ZACA_RSPAMD_CONTROLLER_URL; nil without it.
func zacaRspamdFromEnv() *zacaRspamd {
	url := strings.TrimRight(strings.TrimSpace(os.Getenv("ZACA_RSPAMD_CONTROLLER_URL")), "/")
	if url == "" {
		return nil
	}
	return &zacaRspamd{url: url, password: os.Getenv("ZACA_RSPAMD_PASSWORD")}
}

// zacaRspamdClient connects in 5 s, answers in 60 s and follows no redirect.
var zacaRspamdClient = &http.Client{
	Timeout:   60 * time.Second,
	Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// teach posts raw to the controller's path.
func (c *zacaRspamd) teach(ctx context.Context, path string, raw []byte) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/"+path, bytes.NewReader(raw))
	if err != nil {
		slog.Warn("zaca: rspamd request", "path", path, "error", err)
		return
	}
	request.Header.Set("User-Agent", "Orbit")
	if c.password != "" {
		request.Header.Set("Password", c.password)
	}
	response, err := zacaRspamdClient.Do(request)
	if err != nil {
		slog.Warn("zaca: rspamd did not answer", "path", path, "error", err)
		return
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	// rspamd answers 208 (and says so) for a message it already learned.
	if response.StatusCode/100 == 2 || strings.Contains(string(text), "already learned") {
		slog.Info("zaca: rspamd learned a message", "path", path, "status", response.StatusCode)
	} else {
		slog.Warn("zaca: rspamd did not learn a message", "path", path, "status", response.StatusCode,
			"answer", string(text))
	}
}

// zacaTeachRspamd hands the received messages of the moved threads to rspamd, in the background; nothing without a
// controller.
func (s *Store) zacaTeachRspamd(lessons []zacaLesson) {
	if len(lessons) == 0 {
		return
	}
	controller := zacaRspamdFromEnv()
	if controller == nil {
		return
	}
	go func() {
		ctx := context.Background()
		for _, lesson := range lessons {
			receipts, err := zacaReceived(ctx, s.database, lesson.threadID)
			if err != nil {
				slog.Warn("zaca: the messages to teach rspamd", "thread_id", lesson.threadID, "error", err)
				continue
			}
			for _, receiptID := range receipts {
				raw, err := s.readRaw(ctx, receiptID)
				if err != nil {
					slog.Warn("zaca: a message to teach rspamd", "receipt_id", receiptID.String(), "error", err)
					continue
				}
				controller.teach(ctx, lesson.path, raw)
			}
		}
	}()
}

// zacaReceived is the receipts of the messages thread threadID received, oldest first.
func zacaReceived(ctx context.Context, database *db.Database, threadID string) ([]id.ID, error) {
	rows, err := database.Pool().QueryContext(ctx, "SELECT m.receipt_id FROM mail_thread_messages tm "+
		"JOIN mail_messages m ON m.id = tm.message_id "+
		"WHERE tm.thread_id = $1 AND tm.outgoing = 0 ORDER BY tm.created_at, m.id", threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var receipts []id.ID
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		receiptID, err := parseID(raw)
		if err != nil {
			return nil, err
		}
		receipts = append(receipts, receiptID)
	}
	return receipts, rows.Err()
}
