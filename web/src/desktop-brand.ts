// One geometry and palette for the native window and its generated app icon.
// Coordinates use a 100-unit square. The two short bridges alternate the
// crossing order; the mark is a woven knot, not two stacked links.
export const desktopBrand = {
  background: "#251d50",
  foreground: "#ffb92f",
  paths: [
    "M34 22 L78 66 C90 78 78 90 66 78 L22 34 C10 22 22 10 34 22 Z",
    "M66 22 L22 66 C10 78 22 90 34 78 L78 34 C90 22 78 10 66 22 Z",
    "M45 33 L55 43",
    "M45 57 L55 67",
  ],
} as const;

export const desktopKnotLayers = [
  { path: 0, width: 9, color: desktopBrand.foreground },
  { path: 1, width: 15, color: desktopBrand.background },
  { path: 1, width: 9, color: desktopBrand.foreground },
  { path: 2, width: 15, color: desktopBrand.background },
  { path: 2, width: 9, color: desktopBrand.foreground },
  { path: 3, width: 15, color: desktopBrand.background },
  { path: 3, width: 9, color: desktopBrand.foreground },
] as const;
