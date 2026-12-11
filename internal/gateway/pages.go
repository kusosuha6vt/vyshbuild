package gateway

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/url"
	"strings"
	"time"
)

//go:embed openapi.yaml
var OpenAPISpec []byte

const swaggerUIHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>VyshBuild API — Swagger UI</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css">
  <style>
    body { margin: 0; background: #fafafa; }
    .topbar { display: none; }
  </style>
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.onload = function () {
      SwaggerUIBundle({
        url: "/openapi.yaml",
        dom_id: "#swagger-ui",
        deepLinking: true
      });
    };
  </script>
</body>
</html>`

const baseCSS = `
  :root {
    --bg: #f6f8fa;
    --surface: #ffffff;
    --border: #d8dee4;
    --text: #1f2328;
    --muted: #656d76;
    --green-bg: #dafbe1;
    --green-fg: #116329;
    --yellow-bg: #fff8c5;
    --yellow-fg: #7d4e00;
    --red-bg: #ffebe9;
    --red-fg: #cf222e;
    --gray-bg: #eaeef2;
    --gray-fg: #57606a;
    --accent: #0969da;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif;
    background: var(--bg);
    color: var(--text);
    line-height: 1.5;
  }
  .container { max-width: 1080px; margin: 0 auto; padding: 28px 20px 48px; }
  header {
    display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center;
    gap: 12px; margin-bottom: 24px;
  }
  h1 { margin: 0; font-size: 1.6rem; }
  h2 { margin: 0 0 12px; font-size: 1.15rem; }
  .subtitle { color: var(--muted); font-size: 0.95rem; margin-top: 4px; }
  .nav { display: flex; gap: 12px; flex-wrap: wrap; }
  .nav a, a.link {
    color: var(--accent); text-decoration: none; font-weight: 500;
  }
  .nav a:hover, a.link:hover { text-decoration: underline; }
  .stats {
    display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    gap: 14px; margin-bottom: 24px;
  }
  .card {
    background: var(--surface); border: 1px solid var(--border);
    border-radius: 10px; padding: 18px 20px; margin-bottom: 18px;
  }
  .stat-label { color: var(--muted); font-size: 0.85rem; text-transform: uppercase; letter-spacing: 0.04em; }
  .stat-value { font-size: 2rem; font-weight: 700; margin-top: 4px; }
  .stat-green { color: var(--green-fg); }
  .stat-red { color: var(--red-fg); }
  table { width: 100%; border-collapse: collapse; }
  th, td {
    text-align: left; padding: 11px 12px; border-bottom: 1px solid var(--border);
    vertical-align: top; font-size: 0.92rem;
  }
  th { color: var(--muted); font-weight: 600; background: #f8fafc; }
  tr:last-child td { border-bottom: none; }
  .badge {
    display: inline-block; padding: 2px 9px; border-radius: 999px;
    font-size: 0.78rem; font-weight: 600; letter-spacing: 0.02em;
  }
  .badge-passed, .badge-success { background: var(--green-bg); color: var(--green-fg); }
  .badge-warning { background: var(--yellow-bg); color: var(--yellow-fg); }
  .badge-failed { background: var(--red-bg); color: var(--red-fg); }
  .badge-skipped { background: var(--gray-bg); color: var(--gray-fg); }
  .meta-grid {
    display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
    gap: 12px; font-size: 0.92rem;
  }
  .meta-label { color: var(--muted); font-size: 0.8rem; }
  .mono { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; font-size: 0.86rem; word-break: break-all; }
  .empty { text-align: center; color: var(--muted); padding: 28px 12px; }
  .form-row { display: flex; flex-wrap: wrap; gap: 10px; align-items: end; margin-top: 10px; }
  .field { display: flex; flex-direction: column; gap: 4px; }
  .field label { font-size: 0.82rem; color: var(--muted); }
  input[type=text], input[type=file] {
    padding: 8px 10px; border: 1px solid var(--border); border-radius: 6px; background: #fff;
  }
  button {
    padding: 9px 16px; border: none; border-radius: 6px; background: var(--accent);
    color: #fff; font-weight: 600; cursor: pointer;
  }
  button:hover { opacity: 0.92; }
`

var pageFuncs = template.FuncMap{
	"lower":      strings.ToLower,
	"pathEscape": url.PathEscape,
	"formatTime": func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05 UTC") },
	"badgeClass": func(status string) string {
		switch strings.ToUpper(status) {
		case "SUCCESS", "PASSED":
			return "badge-passed"
		case "WARNING":
			return "badge-warning"
		case "FAILED":
			return "badge-failed"
		default:
			return "badge-skipped"
		}
	},
}

var homeTmpl = template.Must(template.New("home").Funcs(pageFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>VyshBuild — Educational CI-Lite</title>
  <style>` + baseCSS + `</style>
</head>
<body>
  <div class="container">
    <header>
      <div>
        <h1>VyshBuild</h1>
        <div class="subtitle">Educational CI-lite for homework build-readiness verification</div>
      </div>
      <nav class="nav">
        <a href="/swagger">Swagger UI</a>
        <a href="/openapi.yaml">OpenAPI YAML</a>
        <a href="/health">Health JSON</a>
      </nav>
    </header>

    <div class="card">
      <h2>Teacher Assignment Dashboard</h2>
      <div class="subtitle">Inspect green/red build summaries for any assignment ID.</div>
      <form class="form-row" onsubmit="event.preventDefault(); const id = document.getElementById('aid').value.trim(); if (id) window.location='/assignments/' + encodeURIComponent(id) + '/dashboard';">
        <div class="field">
          <label for="aid">Assignment ID</label>
          <input id="aid" type="text" value="hw-03" required>
        </div>
        <button type="submit">Open Dashboard</button>
      </form>
    </div>

    <div class="card">
      <h2>Quick Submission Upload</h2>
      <div class="subtitle">Uploads a homework ZIP to Gateway → File Storing → File Analysis.</div>
      <form class="form-row" action="/submissions" method="post" enctype="multipart/form-data">
        <div class="field">
          <label for="studentId">Student ID</label>
          <input id="studentId" name="studentId" type="text" placeholder="ivanov" required>
        </div>
        <div class="field">
          <label for="assignmentId">Assignment ID</label>
          <input id="assignmentId" name="assignmentId" type="text" value="hw-03" required>
        </div>
        <div class="field">
          <label for="file">Archive (.zip)</label>
          <input id="file" name="file" type="file" required>
        </div>
        <button type="submit">Submit &amp; Check</button>
      </form>
    </div>
  </div>
</body>
</html>`))

var dashboardTmpl = template.Must(template.New("dashboard").Funcs(pageFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>VyshBuild — Assignment {{.AssignmentID}}</title>
  <style>` + baseCSS + `</style>
</head>
<body>
  <div class="container">
    <header>
      <div>
        <h1>Assignment: {{.AssignmentID}}</h1>
        <div class="subtitle">Latest build status per submission</div>
      </div>
      <nav class="nav">
        <a href="/">Home</a>
        <a href="/assignments/{{pathEscape .AssignmentID}}/reports">JSON API</a>
        <a href="/swagger">Swagger UI</a>
      </nav>
    </header>

    <div class="stats">
      <div class="card">
        <div class="stat-label">Total Submissions</div>
        <div class="stat-value">{{.Total}}</div>
      </div>
      <div class="card">
        <div class="stat-label">Green Builds</div>
        <div class="stat-value stat-green">{{.Passed}}</div>
      </div>
      <div class="card">
        <div class="stat-label">Red Builds</div>
        <div class="stat-value stat-red">{{.Failed}}</div>
      </div>
    </div>

    <div class="card" style="padding:0; overflow-x:auto;">
      {{if eq (len .Reports) 0}}
        <div class="empty">No analyzed submissions found for assignment <strong>{{.AssignmentID}}</strong> yet.</div>
      {{else}}
      <table>
        <thead>
          <tr>
            <th>Student</th>
            <th>File</th>
            <th>Status</th>
            <th>Summary</th>
            <th>Checked At</th>
            <th>Links</th>
          </tr>
        </thead>
        <tbody>
          {{range .Reports}}
          <tr>
            <td><strong>{{.StudentID}}</strong></td>
            <td class="mono">{{.FileName}}</td>
            <td>
              <span class="badge {{badgeClass .Status}}">{{.Status}}</span>
              {{if and .Success .HasWarnings}}<span class="badge badge-warning">WARNINGS</span>{{end}}
            </td>
            <td>{{.Summary}}</td>
            <td>{{formatTime .CreatedAt}}</td>
            <td>
              <a class="link" href="/submissions/{{pathEscape .SubmissionID}}/card">Build Card</a>
              &middot;
              <a class="link" href="/submissions/{{pathEscape .SubmissionID}}/file">Download</a>
            </td>
          </tr>
          {{end}}
        </tbody>
      </table>
      {{end}}
    </div>
  </div>
</body>
</html>`))

var cardTmpl = template.Must(template.New("card").Funcs(pageFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>VyshBuild — Build Card {{.Submission.ID}}</title>
  <style>` + baseCSS + `</style>
</head>
<body>
  <div class="container">
    <header>
      <div>
        <h1>Build Card</h1>
        <div class="subtitle mono">Submission {{.Submission.ID}}</div>
      </div>
      <nav class="nav">
        <a href="/assignments/{{pathEscape .Submission.AssignmentID}}/dashboard">Assignment Dashboard</a>
        <a href="/submissions/{{pathEscape .Submission.ID}}">JSON API</a>
        <a href="/submissions/{{pathEscape .Submission.ID}}/file">Download File</a>
      </nav>
    </header>

    <div class="card">
      <div class="meta-grid">
        <div><div class="meta-label">Student</div><strong>{{.Submission.StudentID}}</strong></div>
        <div><div class="meta-label">Assignment</div><strong>{{.Submission.AssignmentID}}</strong></div>
        <div><div class="meta-label">File</div><span class="mono">{{.Submission.FileName}}</span> ({{.Submission.FileSize}} bytes)</div>
        <div><div class="meta-label">Submitted At</div>{{formatTime .Submission.CreatedAt}}</div>
        <div><div class="meta-label">SHA-256</div><span class="mono">{{.Submission.SHA256}}</span></div>
      </div>
    </div>

    {{if .Report}}
    <div class="card">
      <div style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:10px; margin-bottom:14px;">
        <div>
          <span class="badge {{badgeClass .Report.Status}}">{{.Report.Status}}</span>
          {{if and .Report.Success .Report.HasWarnings}}<span class="badge badge-warning">WARNINGS</span>{{end}}
          <strong style="margin-left:8px;">{{.Report.Summary}}</strong>
        </div>
        <div class="subtitle">Checked at {{formatTime .Report.CreatedAt}}</div>
      </div>
      <table>
        <thead>
          <tr>
            <th>Check</th>
            <th>Result</th>
            <th>Details</th>
          </tr>
        </thead>
        <tbody>
          {{range .Report.Checks}}
          <tr>
            <td><strong>{{.Name}}</strong></td>
            <td><span class="badge {{badgeClass .Status}}">{{.Status}}</span></td>
            <td>{{.Details}}</td>
          </tr>
          {{end}}
        </tbody>
      </table>
    </div>
    {{else}}
    <div class="card empty">
      No build report exists for this submission yet. Trigger analysis via <span class="mono">POST /submissions/{{.Submission.ID}}/analysis</span>.
    </div>
    {{end}}
  </div>
</body>
</html>`))

var errorPageTmpl = template.Must(template.New("error").Funcs(pageFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>VyshBuild — {{.Title}}</title>
  <style>` + baseCSS + `</style>
</head>
<body>
  <div class="container">
    <div class="card">
      <h1>{{.StatusCode}} — {{.Title}}</h1>
      <p>{{.Message}}</p>
      <p><a class="link" href="/">Back to Home</a> &middot; <a class="link" href="/swagger">Swagger UI</a></p>
    </div>
  </div>
</body>
</html>`))

func renderHomePage() ([]byte, error) {
	var buf bytes.Buffer
	if err := homeTmpl.Execute(&buf, nil); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderDashboardPage(summary AssignmentSummary) ([]byte, error) {
	var buf bytes.Buffer
	if err := dashboardTmpl.Execute(&buf, summary); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderBuildCardPage(result SubmissionResult) ([]byte, error) {
	var buf bytes.Buffer
	if err := cardTmpl.Execute(&buf, result); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderErrorPage(statusCode int, title, message string) ([]byte, error) {
	var buf bytes.Buffer
	data := struct {
		StatusCode int
		Title      string
		Message    string
	}{
		StatusCode: statusCode,
		Title:      title,
		Message:    message,
	}
	if err := errorPageTmpl.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
