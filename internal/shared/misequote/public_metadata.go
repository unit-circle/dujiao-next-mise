package misequote

import "regexp"

// privateMetadata detects provider attribution and raw trade diagnostics in
// otherwise public text. Do not reject arbitrary links or opaque card codes in
// local instructions and downloaded deliveries.
var privateMetadata = regexp.MustCompile(`(?i)get[\s_-]*codex|mise[\s_-]*bako|上游|供应商|供應商|采购单|採購單|成本|upstream|supplier|procurement|(?:provider|remote|quote|order|request|connection)[\s_-]*(?:order[\s_-]*)?(?:id|no|url)\b|cost[\s_-]*(?:price|amount|cny)|cost\s*["':=：]|order\s*[:：#]|#[a-f0-9]{8}\b|[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}|/workspace/orders|api[_-]?key|stack trace|internal server error`)

func HasPrivateMetadata(text string) bool {
	return privateMetadata.MatchString(text)
}

// PublicNote returns only customer-facing text in an optional note.
func PublicNote(text string) string {
	if HasPrivateMetadata(text) {
		return ""
	}
	return text
}
