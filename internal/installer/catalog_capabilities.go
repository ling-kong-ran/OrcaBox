package installer

import (
	"encoding/json"
	"strings"
)

var capabilityNormalizer = strings.NewReplacer("-", "", "_", "", "/", "", " ", "")

// Compare only explicit protocol metadata. Never classify a model by its
// opaque ID, display name, provider, descriptions or account-specific tags.
func capabilityKind(value string) (chat, nonChat bool) {
	v := strings.TrimPrefix(strings.Trim(strings.ToLower(value), "/"), "v1/")
	v = capabilityNormalizer.Replace(v)
	switch v {
	case "chat", "chatcompletion", "chatcompletions", "responses", "messages", "conversation", "conversational", "generatecontent":
		return true, false
	case "embedding", "embeddings", "textembedding", "textembeddings", "featureextraction", "rerank", "reranker", "reranking",
		"imagegeneration", "imagesgenerations", "imagesedits", "imageediting", "texttoimage", "videogeneration", "texttovideo",
		"audiotranscriptions", "transcription", "speechtotext", "asr", "tts", "texttospeech", "audiospeech", "audiotranslations",
		"moderation", "moderations", "classification", "textclassification":
		return false, true
	}
	return false, false
}

func chatCapable(entry map[string]json.RawMessage) bool {
	if len(entry) == 1 && entry["id"] != nil {
		return true
	}
	denied := false
	for _, name := range []string{"type", "model_type", "mode", "task", "task_type", "pipeline_tag"} {
		var value string
		if raw := entry[name]; raw != nil && json.Unmarshal(raw, &value) == nil {
			chat, other := capabilityKind(value)
			if chat {
				return true
			}
			denied = denied || other
		}
	}
	// A capability flag such as "vision" alone says nothing about chat.
	// An explicit positive signal takes priority over contradictory metadata.
	var flags map[string]json.RawMessage
	if raw := entry["capabilities"]; len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &flags)
	}
	for _, attrs := range []map[string]json.RawMessage{entry, flags} {
		for name, raw := range attrs {
			key := strings.TrimPrefix(capabilityNormalizer.Replace(strings.ToLower(name)), "supports")
			if chat, _ := capabilityKind(key); chat {
				switch string(raw) {
				case "true":
					return true
				case "false":
					if key == "chat" || key == "chatcompletion" || key == "chatcompletions" {
						denied = true
					}
				}
			}
		}
	}
	for _, name := range []string{"capabilities", "supported_endpoints", "supported_endpoint_types", "endpoints", "supported_tasks"} {
		var list []string
		if raw := entry[name]; raw == nil || json.Unmarshal(raw, &list) != nil || len(list) == 0 {
			continue
		}
		onlyOther := true
		for _, item := range list {
			chat, other := capabilityKind(item)
			if chat {
				return true
			}
			onlyOther = onlyOther && other
		}
		denied = denied || onlyOther
	}
	return !denied
}
