package app

import (
	"fmt"
	"io"
	"sort"
	"strings"

	t10deploy "t10-deploy"
	"t10-deploy/internal/catalog"
)

// ModulesDoc writes docs/modules.md from the catalog. make ci fails when the
// committed file differs.
func ModulesDoc(w io.Writer) error {
	cat, err := catalog.Load(t10deploy.Modules())
	if err != nil {
		return err
	}
	fmt.Fprint(w, `---
title: Modules
audience: consumer
kind: reference
status: current
summary: Every module a t10.yaml can turn on - what it runs, needs and links to, and its settings. Generated from the catalog.
---

# Modules

Generated from `+"`modules/`"+` by `+"`go run ./cmd/t10-deploy modules --doc`"+`: don't edit it by hand. [config.md](config.md) says how to turn modules on and give settings.

| Module | What it adds | Needs | Links to |
| --- | --- | --- | --- |
`)
	for _, id := range cat.IDs() {
		m := cat.Modules[id]
		var links []string
		for _, l := range m.Links {
			links = append(links, l.With...)
		}
		fmt.Fprintf(w, "| [`%s`](#%s) | %s | %s | %s |\n", id, id, m.Summary, list(m.Needs()), list(uniq(links)))
	}
	for _, id := range cat.IDs() {
		m := cat.Modules[id]
		fmt.Fprintf(w, "\n## %s\n\n%s\n\n", id, m.Summary)
		var svcs []string
		for _, s := range m.ServiceList() {
			svcs = append(svcs, "`"+s.Name+"`")
		}
		if len(svcs) > 0 {
			fmt.Fprintf(w, "Runs %s.", strings.Join(svcs, ", "))
		}
		if needs := m.Needs(); len(needs) > 0 {
			fmt.Fprintf(w, " Needs %s.", list(needs))
		}
		fmt.Fprintln(w)
		for _, l := range m.Links {
			if l.Note != "" {
				fmt.Fprintf(w, "\n- %s", l.Note)
			}
		}
		for _, n := range m.Notes {
			fmt.Fprintf(w, "\n- %s", n)
		}
		if len(m.Notes) > 0 || hasNote(m) {
			fmt.Fprintln(w)
		}
		if ack, ok := m.Acknowledge["compose"]; ok {
			fmt.Fprintf(w, "\nOn Compose, %s: set `acknowledge: %s` to run it.", ack.Reason, ack.Name)
			if ack.Production != "" {
				fmt.Fprintf(w, " In production it also needs `%s: true`.", ack.Production)
			}
			fmt.Fprintln(w)
		}
		if s := m.SettingList(); len(s) > 0 {
			fmt.Fprint(w, "\n| Setting | Type | Default | |\n| --- | --- | --- | --- |\n")
			for _, x := range s {
				def := ""
				if x.Default != nil {
					def = "`" + strings.ReplaceAll(fmt.Sprint(x.Default), "|", `\|`) + "`"
				}
				doc := x.Doc
				if len(x.RequiredWhen) > 0 {
					var c []string
					for k, v := range x.RequiredWhen {
						c = append(c, k+" is "+v)
					}
					sort.Strings(c)
					doc = strings.TrimSpace("Required when " + strings.Join(c, " and ") + ". " + doc)
				}
				typ := x.Type
				if x.Type == "enum" {
					typ = strings.Join(x.Values, ", ")
				}
				fmt.Fprintf(w, "| `%s` | %s | %s | %s |\n", x.Name, typ, def, strings.ReplaceAll(doc, "|", `\|`))
			}
		}
	}
	return nil
}

func hasNote(m *catalog.Module) bool {
	for _, l := range m.Links {
		if l.Note != "" {
			return true
		}
	}
	return false
}

func list(ids []string) string {
	if len(ids) == 0 {
		return "-"
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = "`" + id + "`"
	}
	return strings.Join(out, ", ")
}
