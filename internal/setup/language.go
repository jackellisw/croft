package setup

import (
	"cmp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// usualLanguage is for somebody whose language Croft can't tell.
const usualLanguage = "en"

// languages are the ones that subtitles come in, by the code that browsers use.
var languages = map[string]string{
	"ar": "Arabic", "bg": "Bulgarian", "bn": "Bengali", "bs": "Bosnian", "ca": "Catalan", "cs": "Czech", "da": "Danish",
	"de": "German", "el": "Greek", "en": "English", "es": "Spanish", "et": "Estonian", "eu": "Basque", "fa": "Persian",
	"fi": "Finnish", "fr": "French", "gl": "Galician", "he": "Hebrew", "hi": "Hindi", "hr": "Croatian", "hu": "Hungarian",
	"id": "Indonesian", "is": "Icelandic", "it": "Italian", "ja": "Japanese", "ko": "Korean", "lt": "Lithuanian",
	"lv": "Latvian", "mk": "Macedonian", "ml": "Malayalam", "ms": "Malay", "nl": "Dutch", "no": "Norwegian", "pl": "Polish",
	"pt": "Portuguese", "pt-BR": "Brazilian Portuguese", "ro": "Romanian", "ru": "Russian", "sk": "Slovak", "sl": "Slovenian",
	"sq": "Albanian", "sr": "Serbian", "sv": "Swedish", "ta": "Tamil", "te": "Telugu", "th": "Thai", "tr": "Turkish",
	"uk": "Ukrainian", "ur": "Urdu", "vi": "Vietnamese", "zh": "Chinese", "zh-TW": "Traditional Chinese",
}

// Language finds the first language that Croft knows in what a browser or this
// machine calls it, such as "de-AT" or "pt_BR.UTF-8". It is empty if there is none.
func Language(called ...string) string {
	for _, name := range called {
		name, _, _ = strings.Cut(strings.ReplaceAll(name, "_", "-"), ".")
		parts := strings.Split(strings.ToLower(name), "-")
		has := func(any ...string) bool {
			return slices.ContainsFunc(parts[1:], func(part string) bool { return slices.Contains(any, part) })
		}
		code := parts[0]
		switch {
		case code == "nb" || code == "nn":
			code = "no"
		case code == "pt" && has("br"):
			code = "pt-BR"
		case code == "zh" && has("tw", "hk", "mo", "hant"):
			code = "zh-TW"
		}
		if languages[code] != "" {
			return code
		}
	}
	return ""
}

// Speaks sets the language for new apps, unless the person chose one.
func (s *Stack) Speaks(language string) { s.wanted.Language = cmp.Or(s.wanted.Language, language) }

// language is the code that an app has for the person's language, and its name.
func (w Wanted) language(p pack.Pack) (code, name string) {
	code = cmp.Or(w.Language, usualLanguage)
	return cmp.Or(p.Run.Languages[code], code), languages[code]
}
