package main

import (
	"errors"
	"time"
)

type Config struct {
	Active          bool     // Wheter ai prs are enabled
	RepoURL         string   // clone github URL
	MaxDiff         int      // Max length of the commit
	Forbidden       []string // Files that ai must not edit
	AllowedAuthors  []string // only comments from these GitHub logins reach the prompt
	Timeout         time.Duration
	AgentTimeout    time.Duration
	MaxExplorations int // exploratory runs per execution. Stops earlier if the agent finds nothing to do
}

var cfg = Config{
	Active:          true,
	RepoURL:         "https://github.com/fersuarezz/Onyx",
	MaxDiff:         100,
	Forbidden:       []string{"tools/agent", ".github"},
	AllowedAuthors:  []string{"fersuarezz"},
	Timeout:         2 * time.Hour,
	AgentTimeout:    30 * time.Minute,
	MaxExplorations: 5,
}

type NewPr struct {
	BranchName  string `json:"branch_name"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type Pr struct {
	Number      int         `json:"number"`
	Title       string      `json:"title"`
	Description string      `json:"body"`
	Branch      string      `json:"headRefName"`
	Comments    []PrComment `json:"comments"`
}

type PrComment struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

type Response interface {
	validate() error
	madeChanges() bool
}

type baseResponse struct {
	MadeChanges   *bool  `json:"made_changes"`
	CommitMessage string `json:"commit_message,omitempty"` // required iff made_changes
	Memory        string `json:"memory,omitempty"`         // empty = don't update memory.md
}

type PrResponse struct {
	baseResponse
	Comment string `json:"comment,omitempty"` // reply on the PR
}

type ExploreResponse struct {
	baseResponse
	NewPr *NewPr `json:"new_pr,omitempty"`
}

func (r baseResponse) madeChanges() bool {
	return r.MadeChanges != nil && *r.MadeChanges
}

func (r baseResponse) validate() error {
	if r.MadeChanges == nil {
		return errors.New("missing made_changes")
	}
	if *r.MadeChanges && r.CommitMessage == "" {
		return errors.New("made_changes but no commit_message")
	}
	if !*r.MadeChanges && r.CommitMessage != "" {
		return errors.New("commit_message given but made_changes is false")
	}
	return nil
}

func (r PrResponse) validate() error {
	err := r.baseResponse.validate()
	if err != nil {
		return err
	}
	if !*r.MadeChanges && r.Comment == "" {
		return errors.New("no changes and no comment")
	}
	return nil
}

func (r ExploreResponse) validate() error {
	err := r.baseResponse.validate()
	if err != nil {
		return err
	}
	if *r.MadeChanges != (r.NewPr != nil) {
		return errors.New("new_pr must be set if and only if made_changes")
	}
	if r.NewPr != nil {
		return r.NewPr.validate()
	}
	return nil
}

func (p NewPr) validate() error {
	if p.BranchName == "" || p.Title == "" || p.Description == "" {
		return errors.New("new_pr requires branch_name, title and description")
	}
	return nil
}

const PROMPT_EXPLORATORY = `
Analiza este repositorio en busca de fallos de seguridad, optimizaciones de rendimiento o bugs. Centrate en cambios pequeños, de máximo {{.MaxDiff}} líneas de diff.
Elige un único problema, el más importante que encuentres, y corrígelo. Si no encuentras nada que merezca la pena, no cambies nada.
Lee antes /memory.md.
{{if .OpenPrs}}Estas PRs tuyas siguen abiertas; no repitas ni solapes sus cambios:
{{range .OpenPrs}}- {{.Title}}: {{.Description}}
{{end}}{{end}}Límites: no toques {{range .Forbidden}}{{.}} {{end}}. No hagas commit.

Al terminar, escribe en /out/response.json solo estos campos:
- made_changes (bool, obligatorio)
- commit_message: una línea en inglés, si y solo si made_changes es true
- new_pr: si y solo si made_changes es true, un objeto con:
  - branch_name: nombre corto en kebab-case, sin prefijo
  - title: título de la PR en inglés
  - description: qué problema has encontrado, por qué lo es y cómo lo has corregido
- memory: contenido final íntegro de memory.md, sólo si has hecho algún cambio
`

const PROMPT_PR = `
Aplica en el repositorio lo que pide el owner en esta PR:
- Título: {{.Title}}
- Descripción: {{.Description}}
- Comentarios del owner:
{{range .Comments}}  - {{.Body}}
{{end}}
Lee antes /memory.md.
Límites: diff máximo de {{.MaxDiff}} líneas. No toques {{range .Forbidden}}{{.}} {{end}}. No hagas commit.

Al terminar, escribe en /out/response.json solo estos campos:
- made_changes (bool, obligatorio)
- commit_message: una línea en inglés, si y solo si made_changes es true
- comment: respuesta en la PR, obligatorio si made_changes es false
- memory: contenido final íntegro de memory.md, sólo si has hecho algún cambio
`
