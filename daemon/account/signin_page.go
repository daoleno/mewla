package account

import "html/template"

// signInPage is the hosted sign-in page. It follows Mewla's look: warm paper,
// ink buttons, one column at phone width, light and dark.
var signInPage = template.Must(template.New("signin").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>Sign in to Mewla</title>
<style>
:root{--bg:#f6f5f1;--card:#fff;--ink:#1d1d1b;--muted:#6b6a64;--line:#e3e1da;--danger:#b42318;--field:#fff}
@media (prefers-color-scheme:dark){:root{--bg:#141413;--card:#1e1e1c;--ink:#f2f1ec;--muted:#a3a29b;--line:#34332f;--danger:#ff7b6b;--field:#262624}}
*{box-sizing:border-box}
body{margin:0;font:16px/1.45 -apple-system,BlinkMacSystemFont,"Segoe UI",system-ui,sans-serif;background:var(--bg);color:var(--ink)}
main{max-width:400px;margin:0 auto;padding:12vh 16px 32px}
.cat{width:44px;height:44px;margin:0 0 20px}
h1{font-size:24px;line-height:1.2;font-weight:650;margin:0 0 20px;letter-spacing:-.01em}
.code{font:600 28px/1 ui-monospace,SFMono-Regular,Menlo,monospace;letter-spacing:.12em;padding:16px;border:1px solid var(--line);border-radius:14px;background:var(--card);text-align:center;margin:0 0 24px}
form{margin:0}
.stack{display:flex;flex-direction:column;gap:10px}
button,.button{display:flex;align-items:center;justify-content:center;gap:10px;width:100%;min-height:48px;padding:0 16px;font:600 16px/1 inherit;font-family:inherit;border-radius:999px;border:1px solid var(--line);background:var(--card);color:var(--ink);cursor:pointer;text-decoration:none}
button.primary{background:var(--ink);color:var(--bg);border-color:var(--ink)}
button svg{width:20px;height:20px;flex:none}
label{display:block;font-size:14px;color:var(--muted);margin:0 0 6px}
input{width:100%;min-height:48px;padding:0 14px;font:inherit;font-size:17px;border:1px solid var(--line);border-radius:12px;background:var(--field);color:var(--ink);margin:0 0 12px}
input.otp{font:600 24px/1 ui-monospace,SFMono-Regular,Menlo,monospace;letter-spacing:.3em;text-align:center}
.error{color:var(--danger);margin:0 0 16px}
.muted{color:var(--muted);margin:0 0 20px}
.more{display:block;margin:18px 0 0;text-align:center;color:var(--muted);font-size:15px}
</style>
</head>
<body>
<main>
<svg class="cat" viewBox="0 0 48 48" aria-hidden="true"><circle cx="24" cy="24" r="24" fill="currentColor" opacity=".08"/><path d="M14 30c0-6 4.5-10 10-10s10 4 10 10c0 3-2 5-5 5H19c-3 0-5-2-5-5Z" fill="currentColor"/><path d="M15 23l1-7 5 4M33 23l-1-7-5 4" fill="currentColor"/></svg>
{{if eq .State "done"}}
<h1>{{if .Link}}Sign-in method added{{else}}You're signed in{{end}}</h1>
<p class="muted">Go back to Mewla.</p>
{{else if eq .State "error"}}
<h1>Sign in to Mewla</h1>
<p class="error">{{.Message}}</p>
{{else if eq .State "enter"}}
<h1>Sign in to Mewla</h1>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
<form method="get" action="/device">
<label for="user_code">Code from Mewla</label>
<input id="user_code" name="user_code" value="{{.UserCode}}" autocomplete="off" autocapitalize="characters" spellcheck="false" required>
<button class="primary" type="submit">Continue</button>
</form>
{{else}}
<h1>{{if .Link}}Add a sign-in method{{else}}Sign in to Mewla{{end}}</h1>
<div class="code" aria-label="Code {{.UserCode}}">{{.UserCode}}</div>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
{{if eq .State "email"}}
<form method="post" action="/device">
<input type="hidden" name="token" value="{{.Token}}"><input type="hidden" name="user_code" value="{{.UserCode}}"><input type="hidden" name="method" value="email">
<label for="email">Email</label>
<input id="email" name="email" type="email" value="{{.Email}}" autocomplete="email" inputmode="email" autocapitalize="none" spellcheck="false" required autofocus>
<button class="primary" type="submit">Send code</button>
</form>
<a class="more" href="/device?user_code={{.UserCode}}">Other ways to sign in</a>
{{else if eq .State "code"}}
<p class="muted">Code sent to {{.Email}}</p>
<form method="post" action="/device">
<input type="hidden" name="token" value="{{.Token}}"><input type="hidden" name="user_code" value="{{.UserCode}}"><input type="hidden" name="method" value="email"><input type="hidden" name="step" value="code">
<label for="code">Code</label>
<input class="otp" id="code" name="code" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9 ]*" maxlength="8" required autofocus>
<button class="primary" type="submit">Sign in</button>
</form>
<a class="more" href="/device?user_code={{.UserCode}}&amp;method=email">Send a new code</a>
{{else}}
<div class="stack">
{{range .Methods}}{{if or (eq $.Only "") (eq $.Only .Method)}}
<form method="post" action="/device"><input type="hidden" name="token" value="{{$.Token}}"><input type="hidden" name="user_code" value="{{$.UserCode}}"><input type="hidden" name="method" value="{{.Method}}">
<button type="submit"{{if eq .Method "apple"}} class="primary"{{end}}>{{if eq .Method "google"}}<svg viewBox="0 0 48 48" aria-hidden="true"><path fill="#EA4335" d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z"/><path fill="#4285F4" d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z"/><path fill="#FBBC05" d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z"/><path fill="#34A853" d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z"/></svg>{{else if eq .Method "apple"}}<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M16.37 12.6c-.02-2.3 1.88-3.41 1.97-3.46-1.07-1.57-2.74-1.78-3.33-1.8-1.42-.14-2.77.84-3.49.84-.72 0-1.83-.82-3.01-.8-1.55.02-2.98.9-3.78 2.29-1.61 2.8-.41 6.94 1.16 9.21.77 1.11 1.68 2.36 2.88 2.31 1.16-.05 1.6-.75 3-.75s1.79.75 3.01.72c1.24-.02 2.03-1.13 2.79-2.25.88-1.29 1.24-2.54 1.26-2.6-.03-.01-2.42-.93-2.45-3.71zM14.08 5.85c.64-.78 1.07-1.85.95-2.93-.92.04-2.04.61-2.7 1.39-.59.69-1.11 1.79-.97 2.85 1.03.08 2.08-.52 2.72-1.31z"/></svg>{{else if eq .Method "github"}}<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M12 .3a12 12 0 0 0-3.8 23.38c.6.12.83-.26.83-.57L9 21.07c-3.34.72-4.04-1.61-4.04-1.61-.55-1.39-1.34-1.76-1.34-1.76-1.08-.74.09-.73.09-.73 1.2.09 1.84 1.24 1.84 1.24 1.07 1.83 2.8 1.3 3.49 1 .1-.78.42-1.31.76-1.61-2.67-.3-5.47-1.33-5.47-5.93 0-1.31.47-2.38 1.24-3.22-.14-.3-.54-1.52.1-3.18 0 0 1-.32 3.3 1.23a11.5 11.5 0 0 1 6 0c2.28-1.55 3.29-1.23 3.29-1.23.64 1.66.24 2.88.12 3.18a4.65 4.65 0 0 1 1.23 3.22c0 4.61-2.8 5.63-5.48 5.92.42.36.81 1.1.81 2.22l-.01 3.29c0 .32.21.7.82.58A12 12 0 0 0 12 .3"/></svg>{{else if eq .Method "email"}}<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" d="M3.5 6.5h17v11h-17zM3.5 7l8.5 6.5L20.5 7"/></svg>{{end}}<span>{{.Label}}</span></button>
</form>
{{end}}{{end}}
</div>
{{if ne .Only ""}}<a class="more" href="/device?user_code={{.UserCode}}">Other ways to sign in</a>{{end}}
{{end}}
{{end}}
</main>
</body>
</html>
`))
