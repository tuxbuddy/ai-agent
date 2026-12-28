package llm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
)

const payloadDigestPrefixBytes = 8

// payloadSummary describes a payload without retaining its contents. It is
// used in logs and errors because prompts, responses and tool results may
// contain credentials or private user data.
func payloadSummary(data []byte) string {
	digest := sha256.Sum256(data)
	return "bytes=" + strconv.Itoa(len(data)) + " sha256=" + hex.EncodeToString(digest[:payloadDigestPrefixBytes])
}

func logPayload(label string, data []byte) {
	log.Debug("%s: %s", label, payloadSummary(data))
}

func logTextPayload(label, text string) {
	logPayload(label, []byte(text))
}

func logJSONPayload(label string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		log.Debug("%s: <unserializable payload>", label)
		return
	}
	logPayload(label, data)
}

func jsonPayloadSummary(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "unserializable payload"
	}
	return payloadSummary(data)
}
