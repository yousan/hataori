# Isolated first-worker clone diagnostic payload

This payload provides partial diagnostic evidence for #1166. It is not a repair or full CI acceptance. The source target is `8a81b7b26108aa8b538497383ebbe13c3170b5a1`, tree `288bda14f91e8e9a0bacf143a027f65a180f8679`, with Go 1.27.4.

One GitHub-hosted `macos-latest` job may invoke only `TestFirstWorkerExpiredHeldAnswer` and `TestFirstWorkerRemovalPreservesSoleCopy`, once and serially. The command uses `-p 1 -parallel 1 -count=1 -timeout 150s`; no fixture deadline or product guard is changed. A pass does not reproduce a failed full-suite macOS run or establish its cause.

The three Go overlays observe clone, synchronization, journal and publication boundaries. Only fixed stage names and allowlisted error categories may leave the process. The unknown-outcome, receipt, workspace-identity and sole-copy checks are unchanged. A tree-walk callback resets its diagnostic stage before observing each entry. Synthetic classifier controls validate instrumentation only; no actual clone fault is injected.

The capture driver verifies the exact source, manifest and file digests before invoking Go. It drops raw test/build/Git output and exceptions without writing them. It records only fixed public test names, stage/category values, public hashes, exit status and bounded counters. It forwards no credential environment fields. The original fixture HOME and TMPDIR are retained on a fresh disposable hosted runner.

Bounds: 4-KiB stream reads, 8-KiB line buffer, 16-MiB observation-volume ceiling, 32-KiB sanitized log, 16-KiB summary, 64 observation keys and eight test markers. Oversized lines are discarded, not truncated into observations. Output beyond the volume ceiling is drained and discarded. Limit violations make the capture incomplete. No automatic retry is performed.

Only `sanitized.log` and `summary.json` may be uploaded, after the bootstrap independently checks their schemas, sizes, file kinds and fixed-value content. Artifact retention is one day. No fixture root, key, configuration, raw log, source checkout or payload is uploaded as diagnostic evidence.

Normal tests retain their existing fixture-owned cleanup. The driver may remove only its newly created instrumentation scratch, after command exit and a matching device/inode check. It never deletes the checkout, payload, output or fixture-created working roots, and adds no PID discovery or signal action. Interrupted jobs establish no fixture-cleanup success; disposal of the hosted VM is separate.

The final payload is source-only preparation and has not been executed. Manifest verification and context checks confer no dispatch authority. Publication, registration, authorization, source ownership, mandatory reviews and all existing full final-head/actual-main CI gates remain separate.
