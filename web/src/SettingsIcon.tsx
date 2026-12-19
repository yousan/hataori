const paths = {
  personal: "M3 4h18v12H3z M8 21h8 M12 16v5",
  layout: "M3 4h18v16H3z M8 4v16 M16 4v16",
  account: "M12 2l8 3v6c0 5-8 11-8 11S4 16 4 11V5z M9 11l2 2 4-4",
  connections: "M8 3v5 M16 3v5 M6 8h12v3a6 6 0 0 1-12 0z M12 17v5",
  agents: "M12 3l10 5-10 5L2 8z M2 12l10 5 10-5 M2 16l10 5 10-5",
  limits: "M4 3v18h17 M8 16v-5 M13 16V6 M18 16v-8",
  permissions: "M5 10h14v11H5z M8 10V6a4 4 0 0 1 8 0v4 M12 14v3",
};

export function SettingsIcon({ category }: { category: keyof typeof paths }) {
  return <svg className="settings-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false"><path d={paths[category]} /></svg>;
}
