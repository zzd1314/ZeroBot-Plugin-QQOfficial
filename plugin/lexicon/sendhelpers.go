package lexicon

import (
	"encoding/json"

	"github.com/wdvxdr1123/ZeroBot/message"
)

func messageText(s string) message.Message {
	return message.Message{message.Text(s)}
}

func messageJSON(s string) message.Message {
	return message.Message{message.JSON(s)}
}

func messageVideo(url string) message.Message {
	return message.Message{message.Video(url)}
}

func messageRecord(url string) message.Message {
	return message.Message{message.Record(url)}
}

func messageAtAll() message.Segment {
	return message.AtAll()
}

func messageIDEmpty() message.ID {
	return message.NewMessageIDFromString("")
}

func jsonMarshal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func jsonUnmarshal(s string, v any) error {
	return json.Unmarshal([]byte(s), v)
}
