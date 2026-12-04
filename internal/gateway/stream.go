package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type eventStream struct {
	w          http.ResponseWriter
	controller *http.ResponseController
}

func newEventStream(w http.ResponseWriter) eventStream {
	w.Header().Set("Content-Type", "text/event-stream")
	return eventStream{w, http.NewResponseController(w)}
}

func (s eventStream) frame(frame string) error {
	_ = s.controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(s.w, frame); err != nil {
		return err
	}
	return s.controller.Flush()
}

func (s eventStream) send(event string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if event == "" {
		return s.frame(fmt.Sprintf("data: %s\n\n", data))
	}
	return s.frame(fmt.Sprintf("event: %s\ndata: %s\n\n", event, data))
}
