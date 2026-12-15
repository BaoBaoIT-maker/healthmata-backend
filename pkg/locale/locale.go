package locale

import "strings"

const (
	LocaleVI = "vi"
	LocaleEN = "en"
)

// I18nMap stores localized strings keyed by normalized locale code (e.g. "vi", "en").
type I18nMap map[string]string

// Normalize maps raw query or Accept-Language header strings to supported locales ("vi" or "en").
func Normalize(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return LocaleVI
	}
	for _, part := range strings.Split(trimmed, ",") {
		tag := strings.TrimSpace(strings.Split(part, ";")[0])
		if strings.HasPrefix(tag, LocaleEN) {
			return LocaleEN
		}
		if strings.HasPrefix(tag, LocaleVI) {
			return LocaleVI
		}
	}
	return LocaleVI
}

// Get returns the localized value for locale, falling back to VI, EN, or any available entry.
func (m I18nMap) Get(loc string) string {
	if len(m) == 0 {
		return ""
	}
	norm := Normalize(loc)
	if val, ok := m[norm]; ok && strings.TrimSpace(val) != "" {
		return val
	}
	if val, ok := m[LocaleVI]; ok && strings.TrimSpace(val) != "" {
		return val
	}
	if val, ok := m[LocaleEN]; ok && strings.TrimSpace(val) != "" {
		return val
	}
	for _, val := range m {
		if strings.TrimSpace(val) != "" {
			return val
		}
	}
	return ""
}
