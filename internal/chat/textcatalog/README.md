# Chat text catalog

This package is an independent catalog mechanism for #1722. It does not load
configuration, embed assets, select recipients, or deliver messages. Runtime
integration and parent #1643 acceptance remain separate work.

`Load(fsys)` reads `*.json` family files at the root of a caller-supplied
`fs.FS`. A caller can use `fs.Sub` to select its catalog data directory. An
empty filesystem is valid; no sibling asset is required.

Each UTF-8 file is a JSON array with rows like this in `example.json`:

```json
[
  {
    "id": "example.notice",
    "en": "Thread {{.thread}} needs attention.\n{{.host}}",
    "ja": "スレッド {{.thread}} の確認が必要です。\n{{.host}}",
    "params": ["thread", "host"],
    "kind": "text"
  }
]
```

IDs start with the filename's family plus a dot and are unique. `kind` is
`text`, `button`, or `description`. Both languages must be nonempty. `params`
is an explicit array (use `[]` when there are none), containing unique ASCII
field names matching `[A-Za-z_][A-Za-z0-9_]*`. Both translations must use
exactly that set of fields.

Only literal text and single-field template actions such as `{{.thread}}`
are supported. Functions, pipelines, nested fields, variables, definitions,
comments, whitespace-trimming actions, and control flow are refused. ASCII
spaces, tabs and newlines around a field are allowed. Repeated fields are
allowed. Keep the existing English punctuation, quoting, spaces and newlines
byte-for-byte.

`catalog.Render(id, language, params)` requires `en` or `ja` and an exact
`map[string]string` of already formatted values. Values are inserted once,
without escaping or recursive interpretation. The caller remains responsible
for service-specific text and button limits. Errors identify the message ID
where available, but never include template bodies or parameter values.

`ResolveLanguage(instance, override)` validates both settings and uses a
nonempty person/scope override, otherwise the instance setting, otherwise
`en`. Only empty, `en`, and `ja` settings are accepted. There is no service
locale detection or configuration access.

To add a family, add `data/<family>.json` and its independent
`<family>_data_test.go` using the standard library. Preserve the schema above
and test English/Japanese completeness, placeholder parity and applicable
button limits. Family assets need no registration table or changes to this
loader; the eventual runtime caller supplies their filesystem. A new front
end receives finished localized text at its existing delivery boundary;
drivers do not translate it. Secret-bearing messages must retain their
existing ephemeral delivery boundary.
