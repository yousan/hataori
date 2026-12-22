import { useEffect, useRef, useState } from "react";
import type { ScopeInfo } from "./api";
import { newKey } from "./act";
import { t, type Key } from "./catalog";
import { readModelDefaults, saveModelDefaults, type ModelDefaultChange, type ModelDefaultView } from "./modelDefaults";

type EditMode = "retain" | "set" | "clear";

// The server sends fixed English source and compatibility tokens; show their
// catalog text. Model names, agent names and versions are identifiers.
const sourceKeys: Readonly<Record<string, Key>> = {
  "stored ordinary override": "modelDefaults.source.stored",
  "scope configuration": "modelDefaults.source.scope",
  "adapter configuration": "modelDefaults.source.adapter",
  "instance configuration": "modelDefaults.source.instance",
  "adapter native default": "modelDefaults.source.native",
};
const compatibilityKeys: Readonly<Record<ModelDefaultView["compatibility"], Key>> = {
  supported: "modelDefaults.compatibility.supported",
  unsupported: "modelDefaults.compatibility.unsupported",
  unknown: "modelDefaults.compatibility.unknown",
};
const sourceText = (source: string) => t(sourceKeys[source] ?? "modelDefaults.source.other");

// Mount alongside #1175's effort editor after the shared transaction service
// is composed. A scope key owns its read/edit state; changing scope cannot
// attach an old response/version to another target.
export function ModelDefaultsSettings({ scopes }: { scopes: ScopeInfo[] }) {
  return <section data-model-defaults="">
    <h2>{t("modelDefaults.title")}</h2>
    <p>{t("modelDefaults.scope")}</p>
    {scopes.map(scope => <ModelDefaultScope key={scope.key} scope={scope} />)}
  </section>;
}

function ModelDefaultScope({ scope }: { scope: ScopeInfo }) {
  const [view, setView] = useState<ModelDefaultView | null>(null);
  const [receipt, setReceipt] = useState<ModelDefaultView | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<number | null>(null);
  const [modelMode, setModelMode] = useState<EditMode>("retain");
  const [effortMode, setEffortMode] = useState<EditMode>("retain");
  const [model, setModel] = useState("");
  const [effort, setEffort] = useState("");
  const [pending, setPending] = useState<ModelDefaultChange | null>(null);
  const generation = useRef(0);
  useEffect(() => {
    const current = ++generation.current;
    setBusy(true);
    setFailure(null);
    setView(null);
    setPending(null);
    setModelMode("retain");
    setEffortMode("retain");
    void readModelDefaults(scope.key).then(result => {
      if (generation.current !== current) return;
      if (result.ok && result.view.target.kind === "ordinary-default" && result.view.target.scope === scope.key) setView(result.view);
      else setFailure(result.ok ? 0 : result.status);
      setBusy(false);
    });
    return () => { generation.current++; };
  }, [scope.key, attempt]);

  async function save(retry?: ModelDefaultChange) {
    if (busy || (!view && !retry)) return;
    const current = generation.current;
    const change: ModelDefaultChange = retry ?? { target: view!.target, version: view!.version, key: newKey(),
      ...(modelMode === "retain" ? {} : { model: modelMode === "clear" ? "" : model }),
      ...(effortMode === "retain" ? {} : { effort: effortMode === "clear" ? "" : effort }) };
    setBusy(true);
    setFailure(null);
    setPending(change);
    const result = await saveModelDefaults(change);
    if (generation.current !== current) return;
    setBusy(false);
    setView(null); // another mutation always needs a new authoritative read
    if (result.ok && result.view.target.scope === scope.key && result.view.target.kind === "ordinary-default") {
      setReceipt(result.view);
      setPending(null);
    } else {
      setFailure(result.ok ? 0 : result.status);
      if (!result.ok && result.status !== 0) setPending(null);
    }
  }

  const failureKey = failure === 409 ? "modelDefaults.conflict" : failure === 422 ? "modelDefaults.unsupportedSelection" : failure === 503 ? "modelDefaults.unknownSelection" : failure === 403 ? "modelDefaults.refused" : failure === 404 || failure === 501 ? "modelDefaults.unavailable" : "modelDefaults.failed";
  const changed = modelMode !== "retain" || effortMode !== "retain";
  const valid = (modelMode !== "set" || model.trim() !== "") && (effortMode !== "set" || effort.trim() !== "");
  return <fieldset data-model-default-scope={scope.key}>
    <legend>{scope.name || scope.key}</legend>
    {failure !== null ? <p role="status">{t(failureKey)}</p> : null}
    {busy ? <p role="status">{t("settings.checking")}</p> : null}
    <button type="button" disabled={busy} onClick={() => setAttempt(n => n + 1)}>{t("modelDefaults.read")}</button>
    {pending && failure === 0 ? <button type="button" disabled={busy} onClick={() => void save(pending)}>{t("modelDefaults.retryReceipt")}</button> : null}
    {view ? <>
      <ModelDefaultReadback view={view} />
      <label>{t("modelDefaults.model")}<select disabled={busy} value={modelMode} onChange={event => setModelMode(event.target.value as EditMode)}>
        <option value="retain">{t("modelDefaults.retain")}</option><option value="set">{t("modelDefaults.set")}</option><option value="clear">{t("modelDefaults.clear")}</option>
      </select></label>
      {modelMode === "set" ? <input aria-label={t("modelDefaults.model")} maxLength={200} disabled={busy} value={model} onChange={event => setModel(event.target.value)} /> : null}
      <label>{t("modelDefaults.effort")}<select disabled={busy} value={effortMode} onChange={event => setEffortMode(event.target.value as EditMode)}>
        <option value="retain">{t("modelDefaults.retain")}</option><option value="set">{t("modelDefaults.set")}</option><option value="clear">{t("modelDefaults.clear")}</option>
      </select></label>
      {effortMode === "set" ? <input aria-label={t("modelDefaults.effort")} maxLength={32} disabled={busy} value={effort} onChange={event => setEffort(event.target.value)} /> : null}
      <button type="button" disabled={busy || !changed || !valid} onClick={() => void save()}>{t("modelDefaults.save")}</button>
    </> : null}
    {receipt ? <div role="status" data-model-default-receipt=""><h3>{t("modelDefaults.receipt")}</h3><ModelDefaultReadback view={receipt} /></div> : null}
  </fieldset>;
}

function ModelDefaultReadback({ view }: { view: ModelDefaultView }) {
  return <dl>
    <dt>{t("modelDefaults.agent")}</dt><dd>{view.agent}</dd>
    <dt>{t("modelDefaults.model")}</dt><dd>{t("modelDefaults.field", { stored: view.model.stored, configured: view.model.configured, requested: view.model.requested, source: sourceText(view.model.source) })}{view.model.stale ? t("modelDefaults.stale") : null}</dd>
    <dt>{t("modelDefaults.effort")}</dt><dd>{t("modelDefaults.field", { stored: view.effort.stored, configured: view.effort.configured, requested: view.effort.requested, source: sourceText(view.effort.source) })}</dd>
    <dt>{t("modelDefaults.resolved")}</dt><dd>{t("modelDefaults.pair", { model: view.resolved_model, effort: view.resolved_effort })}</dd>
    <dt>{t("modelDefaults.compatibility")}</dt><dd>{t(compatibilityKeys[view.compatibility] ?? "modelDefaults.compatibility.unknown")}</dd>
    <dt>{t("modelDefaults.version")}</dt><dd>{view.version}</dd>
  </dl>;
}
