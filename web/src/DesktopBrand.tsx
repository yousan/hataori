import { t } from "./catalog";
import { desktopBrand, desktopKnotLayers } from "./desktop-brand";

export function DesktopBrand() {
  return <div className="desktop-brand">
    <svg viewBox="0 0 100 100" aria-hidden="true" focusable="false">
      <rect x="2" y="2" width="96" height="96" rx="22" fill={desktopBrand.background} />
      {desktopKnotLayers.map((layer, i) => <path key={i} d={desktopBrand.paths[layer.path]} fill="none" stroke={layer.color} strokeWidth={layer.width} strokeLinecap="round" strokeLinejoin="round" />)}
    </svg>
    <span>{t("app.title")}</span>
  </div>;
}
