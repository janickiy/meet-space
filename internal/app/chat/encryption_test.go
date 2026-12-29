package chatapp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/chat"
)

func TestPersonalMessageBodyLimit(t *testing.T) {
	body, err := json.Marshal(chat.SendRequest{Ciphertext: make([]byte, chat.MaxCiphertextBytes)})
	if err != nil {
		t.Fatal(err)
	}
	bind := func(handler *Handler, payload []byte) bool {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		return handler.bindMessage(c, &chat.SendRequest{})
	}
	personal := NewHandler(nil).ForConversations()
	if !bind(personal, body) {
		t.Fatal("the maximum base64 envelope must fit")
	}
	if bind(NewHandler(nil), body) {
		t.Fatal("conference body limit changed")
	}
	if bind(personal, append(body, bytes.Repeat([]byte(" "), 4096)...)) {
		t.Fatal("excessive message size accepted")
	}
	if bind(personal, []byte(`{"unrecognized":1}`)) {
		t.Fatal("unknown field accepted")
	}
}
