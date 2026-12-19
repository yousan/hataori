# Login kind captures

`subscription.txt` is the real status line published in issue #1436, also
recorded by the existing 0.163.0/login_status capture.

`api-key.txt` is stderr from Codex 0.163.0 `login status`, captured on
2026-12-03 after `login --with-api-key` in a fresh, isolated file credential
store with the deliberately invalid value `fixture-not-a-real-key`.
No real credentials or production configuration were used. No provider
request was made. The masked suffix is the CLI's unmodified output.
