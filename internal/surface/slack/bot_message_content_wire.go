package slack

import "encoding/json"

// decodeBotMessageContentWire extracts only the top-level body and observed
// address of a bot_message. The subtype supplies no author provenance: in
// particular, missing app_id does not mean another app. No author classifier,
// admission, permission check or delivery callback is involved here.
// Text is decoded once and must not be parsed for markup again. Errors return
// zero facts and the existing fixed, payload-free content/address diagnostics.
func decodeBotMessageContentWire(in messageAddressWireInput, data []byte) (messageContentFacts, error) {
	fields, ok := messageContentWireObject(data)
	if !ok {
		return messageContentFacts{}, errMessageContentMalformed
	}
	if kind, ok := wireString(fields["type"]); !ok || kind != "message" {
		return messageContentFacts{}, errMessageContentUnsupported
	}
	if subtype, ok := wireString(fields["subtype"]); !ok || subtype != "bot_message" {
		return messageContentFacts{}, errMessageContentUnsupported
	}
	text, ok := wireString(fields["text"])
	if !ok {
		return messageContentFacts{}, errMessageContentMalformed
	}
	if in.Workspace == "" {
		return messageContentFacts{}, errMessageAddressInput
	}
	var ev messageAddressWireObject
	if json.Unmarshal(data, &ev) != nil {
		return messageContentFacts{}, errMessageAddressMalformed
	}
	if ev.DeletedTS.set || ev.Message.obj != nil || ev.Previous.obj != nil {
		return messageContentFacts{}, errMessageAddressUnsupported
	}
	// An embedded parent must describe a posted message, not an edit/delete
	// event whose outer timestamp identifies the event instead of its subject.
	if root := ev.Root.obj; root != nil {
		if (root.Type.set && root.Type.value != "message") ||
			(root.Subtype.set && root.Subtype.value != "bot_message") ||
			root.DeletedTS.set || root.Message.obj != nil || root.Previous.obj != nil {
			return messageContentFacts{}, errMessageAddressUnsupported
		}
	}
	channel, err := messageAddressChannel(in.Channel, ev.Channel)
	if err != nil {
		return messageContentFacts{}, err
	}
	address := messageAddressFacts{Workspace: in.Workspace, Channel: channel}
	if ev.ChannelType.set {
		if ev.ChannelType.value == "" {
			return messageContentFacts{}, errMessageAddressMalformed
		}
		if root := ev.Root.obj; root != nil && root.ChannelType.set && root.ChannelType.value != ev.ChannelType.value {
			return messageContentFacts{}, errMessageAddressIdentity
		}
		address.ChannelType = ev.ChannelType.value
		address.Direct = address.ChannelType == "im"
	}
	address.ID, address.Root, err = address.posted(&ev)
	if err != nil {
		return messageContentFacts{}, err
	}
	address.Kind = inboundChannelPost
	if address.Root != nil {
		address.Kind = inboundReply
	}
	return messageContentFacts{Address: address, Text: decodeInboundText(text)}, nil
}
