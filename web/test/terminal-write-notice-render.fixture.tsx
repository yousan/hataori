import { renderToStaticMarkup } from "react-dom/server";
import type { ReactElement, ReactNode } from "react";
import { TerminalWriteNotice } from "../src/TerminalWriteNotice";

export function render(pending: string | null, onDismiss = () => {}) {
  return renderToStaticMarkup(<TerminalWriteNotice pending={pending} onDismiss={onDismiss} />);
}

// Inspect the actual native button and invoke its handler without a browser.
export function dismissButton(pending: string | null, onDismiss: () => void) {
  let button: ReactElement<{ type: string; onClick: () => void }> | undefined;
  const walk = (node: ReactNode): void => {
    if (Array.isArray(node)) return node.forEach(walk);
    if (!node || typeof node !== "object") return;
    const element = node as ReactElement<{ type: string; onClick: () => void; children?: ReactNode }>;
    if (element.type === "button") button = element;
    walk(element.props.children);
  };
  walk(TerminalWriteNotice({ pending, onDismiss }));
  return button;
}
