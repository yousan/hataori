import type { ComponentProps } from "react";
import { NarrowList } from "./Narrow";
import { ChannelSelector } from "./ChannelSelector";
import { t } from "./catalog";
import type { ChannelFilterControl } from "./useChannelFilter";
import { channelList } from "./channelFilter";

// Keep NarrowList's machine/state classification entirely with its owner.
// Only its presentation input is projected; App's original data/action paths,
// attention access and host terminal props remain unchanged.
export function ChannelNarrowList({ channels, ...props }: ComponentProps<typeof NarrowList> & { channels: ChannelFilterControl }) {
  const threads = channelList(props.threads, channels.selected, props.attention);
  const filteredEmpty = !!props.threads?.length && threads?.length === 0;
  return (
    <div className="channel-narrow-list" data-channel-empty={filteredEmpty ? "yes" : undefined}>
      <ChannelSelector control={channels} />
      {filteredEmpty && channels.selected.size > 0 && <p className="none">{t("channels.noThreads")}</p>}
      <NarrowList {...props} threads={threads} />
    </div>
  );
}
