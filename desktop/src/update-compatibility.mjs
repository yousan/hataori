const text = value => typeof value === 'string' && value.length > 0;
const protocol = value => typeof value === 'string' && /^[1-9][0-9]*\.[0-9]+$/u.test(value);
const schema = value => Number.isSafeInteger(value) && value > 0;
const digest = value => typeof value === 'string' && /^[0-9a-f]{64}$/u.test(value);
const executables = ['hataori', 'hataori-desktop-transport'];
// Exactly the two named own keys, each a digest. Comparing a joined key list
// would accept one key whose name contains the separator.
const executableFiles = files => files !== null && typeof files === 'object' && !Array.isArray(files) &&
  Reflect.ownKeys(files).length === executables.length &&
  executables.every(name => Object.hasOwn(files, name) && digest(files[name]));

// A canonical identity for the facts used below, including both executable
// digests. This does NOT verify a manifest, its provenance or executable bytes.
// Only an authoritative caller may supply verifiedIdentity after verification.
export function updateReleaseIdentity(manifest) {
  if (!manifest || manifest.format !== 1 || !text(manifest.version) ||
      !/^[0-9a-f]{40}$/u.test(manifest.commit) ||
      !['darwin', 'linux'].includes(manifest.platform) || !['arm64', 'x64'].includes(manifest.arch) ||
      !schema(manifest.schema) || !protocol(manifest.control_protocol) || !text(manifest.host_capability) ||
      !executableFiles(manifest.files)) return null;
  return JSON.stringify([manifest.format, manifest.version, manifest.commit, manifest.platform, manifest.arch,
    manifest.schema, manifest.control_protocol, manifest.host_capability,
    manifest.files.hataori, manifest.files['hataori-desktop-transport']]);
}

const refuse = reason => Object.freeze({ eligible: false, reason });

// Pure advice for either an update or a rollback, never installation authority.
// candidate.manifest has already passed the existing manifest/provenance policy.
// current is an authoritative snapshot, not process/path guesses. Database and
// per-host compatibility results are explicit, candidate-bound facts, not schema
// ordering or an assumption that an older executable can read newer data.
// Recollect these facts under the update lock before any future switch.
export function decideUpdateCompatibility({ candidate, current } = {}) {
  const identity = updateReleaseIdentity(candidate?.manifest);
  if (!identity) return refuse('release_unknown');
  if (!text(candidate.verifiedIdentity)) return refuse('verification_unknown');
  if (candidate.verifiedIdentity !== identity) return refuse('verification_mismatch');
  const manifest = candidate.manifest;
  if (![candidate.appVersion, candidate.daemonVersion, current?.appVersion, current?.daemonVersion].every(text)) return refuse('version_unknown');
  if (candidate.appVersion !== manifest.version || candidate.daemonVersion !== manifest.version ||
      current.appVersion !== current.daemonVersion) return refuse('version_mismatch');
  if (!text(current.platform) || !text(current.arch)) return refuse('platform_unknown');
  if (current.platform !== manifest.platform || current.arch !== manifest.arch) return refuse('platform_mismatch');
  // Exact protocol equality is deliberately conservative; minor negotiation
  // belongs to a later authoritative collector, not an inferred semver rule.
  if (!protocol(current.controlProtocol)) return refuse('protocol_unknown');
  if (current.controlProtocol !== manifest.control_protocol) return refuse('protocol_mismatch');
  const database = current.database;
  if (!schema(database?.schema) || !database.compatibility ||
      typeof database.compatibility.compatible !== 'boolean') return refuse('database_unknown');
  if (database.compatibility.candidateIdentity !== identity || database.compatibility.schema !== database.schema) return refuse('database_identity_mismatch');
  if (!database.compatibility.compatible) return refuse('database_incompatible');
  if (current.hosts?.complete !== true || !Array.isArray(current.hosts.entries)) return refuse('hosts_unknown');
  const runs = new Set();
  for (const host of current.hosts.entries) {
    if (!text(host?.runIdentity) || !text(host.releaseIdentity) || runs.has(host.runIdentity)) return refuse('host_identity_unknown');
    runs.add(host.runIdentity);
    if (!protocol(host.controlProtocol)) return refuse('host_protocol_unknown');
    if (host.controlProtocol !== manifest.control_protocol) return refuse('host_protocol_mismatch');
    if (!Array.isArray(host.capabilities) || !host.capabilities.every(text)) return refuse('host_capability_unknown');
    if (!host.capabilities.includes(manifest.host_capability)) return refuse('host_capability_mismatch');
    const proof = host.compatibility;
    if (!proof || typeof proof.compatible !== 'boolean') return refuse('host_compatibility_unknown');
    if (proof.candidateIdentity !== identity || proof.runIdentity !== host.runIdentity ||
        proof.releaseIdentity !== host.releaseIdentity) return refuse('host_compatibility_mismatch');
    if (!proof.compatible) return refuse('host_incompatible');
  }
  return Object.freeze({ eligible: true, reason: 'compatible' });
}
