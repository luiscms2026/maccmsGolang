package pwa

import "strings"

// offlineTexts is the four translated offline-shell strings (v11
// app/lang/*.php keys pwa.offline_title/desc/home/reload).
type offlineTexts struct {
	Title  string
	Desc   string
	Home   string
	Reload string
}

// offlineTextTable holds the nine languages' offline shell texts, verbatim
// from v11 app/lang/{lang}.php (zh-Hans is the factory default).
var offlineTextTable = map[string]offlineTexts{
	"zh-Hans": {
		Title:  "当前无法连接网络",
		Desc:   "请检查网络连接后重试，已访问过的内容可能暂时无法打开。",
		Home:   "返回首页",
		Reload: "重新加载",
	},
	"zh-Hant": {
		Title:  "目前無法連線網路",
		Desc:   "請檢查網路連線後重試，已造訪過的內容可能暫時無法開啟。",
		Home:   "返回首頁",
		Reload: "重新載入",
	},
	"en": {
		Title:  "You are offline",
		Desc:   "Please check your network connection and try again. Content you have visited may be temporarily unavailable.",
		Home:   "Back to home",
		Reload: "Reload",
	},
	"ja": {
		Title:  "現在ネットワークに接続できません",
		Desc:   "ネットワーク接続を確認してもう一度お試しください。以前に表示したコンテンツも一時的に開けない場合があります。",
		Home:   "ホームに戻る",
		Reload: "再読み込み",
	},
	"ko": {
		Title:  "현재 네트워크에 연결할 수 없습니다",
		Desc:   "네트워크 연결을 확인한 후 다시 시도하세요. 이전에 방문한 콘텐츠도 일시적으로 열리지 않을 수 있습니다.",
		Home:   "홈으로 돌아가기",
		Reload: "새로고침",
	},
	"de": {
		Title:  "Keine Netzwerkverbindung",
		Desc:   "Bitte prüfen Sie Ihre Netzwerkverbindung und versuchen Sie es erneut. Bereits besuchte Inhalte sind möglicherweise vorübergehend nicht verfügbar.",
		Home:   "Zurück zur Startseite",
		Reload: "Neu laden",
	},
	"es": {
		Title:  "Sin conexión a la red",
		Desc:   "Compruebe su conexión de red e inténtelo de nuevo. Es posible que el contenido visitado no esté disponible temporalmente.",
		Home:   "Volver al inicio",
		Reload: "Recargar",
	},
	"fr": {
		Title:  "Impossible de se connecter au réseau",
		Desc:   "Vérifiez votre connexion réseau et réessayez. Les contenus déjà consultés peuvent être temporairement indisponibles.",
		Home:   "Retour à l'accueil",
		Reload: "Recharger",
	},
	"pt": {
		Title:  "Sem conexão com a rede",
		Desc:   "Verifique sua conexão de rede e tente novamente. O conteúdo já visitado pode estar temporariamente indisponível.",
		Home:   "Voltar ao início",
		Reload: "Recarregar",
	},
}

// offlineTextsFor returns the texts for a resolved language, falling back to
// zh-Hans when the tag is not in the table (defensive; resolveLang already
// guarantees one of the nine tags).
func offlineTextsFor(lang string) offlineTexts {
	if t, ok := offlineTextTable[lang]; ok {
		return t
	}
	return offlineTextTable[DefaultLang]
}

// offlineHTML renders the inline-styled offline shell (v11 PwaService::
// offlineHtml). It is byte-equivalent to the v11 output: no external script,
// no analytics, no SW registration; the icon and the home link are the bare
// un-prefixed paths; title/desc/home/reload and lang are HTML-escaped with
// PHP htmlspecialchars(ENT_QUOTES|ENT_SUBSTITUTE) semantics.
func offlineHTML(lang string, t offlineTexts) string {
	e := escapeHTML

	return `<!DOCTYPE html><html lang="` + e(lang) + `"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<meta name="robots" content="noindex">` +
		`<title>` + e(t.Title) + `</title>` +
		`<style>html,body{margin:0;height:100%;font-family:system-ui,-apple-system,"Segoe UI",sans-serif;background:` + BackgroundColor + `;color:#222}` +
		`main{min-height:100%;display:flex;flex-direction:column;align-items:center;justify-content:center;padding:24px;text-align:center}` +
		`img{width:96px;height:96px;border-radius:20px;margin-bottom:20px}h1{font-size:20px;margin:0 0 8px}p{margin:0 0 24px;color:#666;font-size:14px}` +
		`a,button{display:inline-block;margin:0 6px;padding:10px 20px;border-radius:8px;border:1px solid ` + ThemeColor + `;font-size:14px;cursor:pointer;text-decoration:none}` +
		`a{background:` + ThemeColor + `;color:#fff}button{background:#fff;color:` + ThemeColor + `}</style></head>` +
		`<body><main><img src="` + IconDir + `icon-192.png" alt="">` +
		`<h1>` + e(t.Title) + `</h1><p>` + e(t.Desc) + `</p>` +
		`<div><a href="/">` + e(t.Home) + `</a>` +
		`<button type="button" onclick="location.reload()">` + e(t.Reload) + `</button></div></main></body></html>`
}

// escapeHTML reproduces PHP htmlspecialchars($s, ENT_QUOTES | ENT_SUBSTITUTE,
// 'UTF-8'): & < > " ' are escaped to &amp; &lt; &gt; &quot; &#039;, and an
// invalid UTF-8 byte becomes U+FFFD (range over a Go string does exactly
// that). Note Go's html.EscapeString is NOT used: it emits &#34;/&#39; and
// would diverge from v11's &quot;/&#039;.
func escapeHTML(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#039;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
