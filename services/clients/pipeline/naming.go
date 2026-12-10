package pipeline

import (
	"crypto/rand"
	"encoding/json"
	"strings"
	"time"
)

const (
	maxRemoteNameLen       = 100
	maxNameConflictRetries = 3
	conflictSuffixLen      = 4
	conflictSuffixCharset  = "0123456789abcdefghijklmnopqrstuvwxyz"
)

func generateConflictSafeName(baseName string) string {
	var raw [conflictSuffixLen]byte
	var suffixBytes [conflictSuffixLen]byte
	if _, err := rand.Read(raw[:]); err != nil {
		seed := uint64(time.Now().UnixNano())
		for i := range suffixBytes {
			suffixBytes[i] = conflictSuffixCharset[seed%uint64(len(conflictSuffixCharset))]
			seed /= uint64(len(conflictSuffixCharset))
			if seed == 0 {
				seed = uint64(i + 17)
			}
		}
	} else {
		for i, b := range raw {
			suffixBytes[i] = conflictSuffixCharset[int(b)%len(conflictSuffixCharset)]
		}
	}

	suffix := "_" + string(suffixBytes[:])
	base := strings.TrimSpace(baseName)
	if base == "" {
		return "scheme" + suffix
	}

	maxBaseRunes := maxRemoteNameLen - len(suffix)
	runes := []rune(base)
	if len(runes) > maxBaseRunes {
		truncated := strings.TrimRight(string(runes[:maxBaseRunes]), "_- ")
		if truncated == "" {
			truncated = string(runes[:maxBaseRunes])
		}
		base = truncated
	}
	return base + suffix
}

func isDuplicateRemoteNameError(code, message string) bool {
	if isDuplicateCheckerTaskError(code, message) {
		return true
	}
	msgLower := strings.ToLower(strings.TrimSpace(message))
	if msgLower == "" {
		return false
	}
	for _, kw := range []string{
		"已存在",
		"已经存在",
		"同名",
		"重名",
		"重复",
		"duplicate",
		"already exist",
	} {
		if strings.Contains(msgLower, kw) {
			return true
		}
	}
	return false
}

type remoteErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
}

type remoteErrorEnvelope struct {
	Status    string             `json:"status"`
	Result    json.RawMessage    `json:"result"`
	Code      string             `json:"code"`
	Message   string             `json:"message"`
	Reason    string             `json:"reason"`
	ErrorCode string             `json:"error_code"`
	ErrorMsg  string             `json:"error_msg"`
	Error     *remoteErrorDetail `json:"error"`
}

func parseRemoteErrorEnvelope(body []byte) (code, message string) {
	if len(body) == 0 {
		return "", ""
	}
	var env remoteErrorEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return "", ""
	}
	if env.Error != nil {
		code = strings.TrimSpace(env.Error.Code)
		message = strings.TrimSpace(env.Error.Message)
		if message == "" {
			message = strings.TrimSpace(env.Error.Reason)
		}
	}
	if code == "" {
		code = strings.TrimSpace(env.Code)
	}
	if code == "" {
		code = strings.TrimSpace(env.ErrorCode)
	}
	if message == "" {
		message = strings.TrimSpace(env.Message)
	}
	if message == "" {
		message = strings.TrimSpace(env.Reason)
	}
	if message == "" {
		message = strings.TrimSpace(env.ErrorMsg)
	}
	if message == "" && len(env.Result) > 0 {
		var resStr string
		if err := json.Unmarshal(env.Result, &resStr); err == nil {
			message = strings.TrimSpace(resStr)
		}
	}
	return code, message
}
