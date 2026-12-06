import { useId } from "react";
import { t } from "./catalog";
import { searchChannels, toggleChannel, toggleFavorite, type ChannelPreset } from "./channelFilter";
import type { ChannelFilterControl } from "./useChannelFilter";
import "./channelSelector.css";

export function ChannelSelector({ control }: { control: ChannelFilterControl }) {
  const { options, ready, preference, selected, query, memoryOnly, onQuery, onChange, onReset } = control;
  const id = useId();
  const found = searchChannels(options, query);
  return (
    <section className="channel-filter" aria-label={t("channels.label")}>
      <div className="channel-filter-heading">
        <strong>{t("channels.label")}</strong>
        <button type="button" onClick={onReset}>{t("channels.reset")}</button>
      </div>
      <details>
        <summary>{ready ? t("channels.selected", { n: selected.size, total: options.length }) : t("channels.loading")}</summary>
        <div className="channel-filter-presets" role="group" aria-label={t("channels.presets")}>
          {(["all", "served", "favorites"] as const).map((preset: Exclude<ChannelPreset, "custom">) => (
            <button type="button" key={preset} data-preset={preset} aria-pressed={preference.preset === preset}
              onClick={() => onChange({ ...preference, preset })}>{t(`channels.${preset}`)}</button>
          ))}
        </div>
        <label htmlFor={id}>{t("channels.search")}</label>
        <input id={id} type="search" value={query} placeholder={t("channels.search")} onChange={(e) => onQuery(e.target.value)} />
        {!ready ? <p role="status">{t("channels.loading")}</p> : options.length === 0 ? <p role="status">{t("channels.none")}</p> : found.length === 0 ? (
          <p role="status">{t("channels.noMatch")}</p>
        ) : (
          <ul className="channel-filter-options" aria-label={t("channels.choices")}>
            {found.map((c) => (
              <li key={c.key} data-channel-option={c.key}>
                <label><input type="checkbox" checked={selected.has(c.key)} onChange={() => onChange(toggleChannel(preference, options, c.key))} />
                  <span>{c.name}</span></label>
                <button type="button" aria-label={t("channels.favorite", { name: c.name })} aria-pressed={preference.favorites.includes(c.key)}
                  onClick={() => onChange(toggleFavorite(preference, c.key))}>{t(preference.favorites.includes(c.key) ? "channels.starred" : "channels.star")}</button>
              </li>
            ))}
          </ul>
        )}
        <p className="channel-filter-note">{t(memoryOnly ? "channels.memory" : "channels.personal")}</p>
      </details>
      {ready && options.length > 0 && selected.size === 0 && <p role="status">{t(preference.preset === "favorites" && preference.favorites.length === 0 ? "channels.noFavorites" : "channels.empty")}</p>}
      <p className="channel-filter-note">{t("channels.presentation")}</p>
    </section>
  );
}
