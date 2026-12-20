package supervisor

// snapshotAccessModel is a filesystem capability fact, never a privacy or
// durability certificate. Zero means unsupported/unverified. Callers still
// need every ownership, private mode, access/default ACL and object check.
type snapshotAccessModel uint8

const snapshotPOSIXModeACL snapshotAccessModel = 1
