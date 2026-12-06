package store

// ApprovalInputPrefix is the private receipt namespace of guarded approval
// sends. Ordinary Send always uses a scope-prefixed namespace instead.
const ApprovalInputPrefix = "approval-input:"

// LegacyApprovalInputPrefix freezes requests whose old receipt might have
// accepted their reason. Old receipts did not prove the approval path.
const LegacyApprovalInputPrefix = "approval-legacy-input:"

var approvalInputMigration = Migration{
	Name: "approval input receipts",
	Up: execAll(`
		INSERT INTO inbox (key, data, accepted_at)
		SELECT '` + LegacyApprovalInputPrefix + `' || a.handle, '', i.accepted_at
		FROM approvals a
		JOIN threads t ON t.id = a.asks_in
		JOIN inbox i ON i.key = 'send:' || t.scope || char(0) || 'approval:' || a.handle
		WHERE a.state = 'open'
		  AND json_extract(CASE WHEN json_valid(i.data) THEN i.data ELSE '{}' END, '$.thread') = a.target
		  AND json_extract(CASE WHEN json_valid(i.data) THEN i.data ELSE '{}' END, '$.session') = a.session_id
		ON CONFLICT (key) DO NOTHING`),
}
