package discord

import (
	"context"
	"reflect"
	"testing"

	"github.com/disgoorg/snowflake/v2"

	"github.com/yousan/hataori/internal/surface"
)

// The order Layout gives channels and categories, checked against the
// driver's kept layout filled directly with channel values: no gateway
// payload is parsed and none is written here. These cases check the
// expected order that Layout's comparators state (type class, then
// position, then id; categories by position, then id), not an order
// observed in Discord's client: they guard the merged order against
// regressions and do not stand in for #613's captures or client checks.
func TestLayoutOrder(t *testing.T) {
	const guild snowflake.ID = 1000000000000000800
	channel := func(id snowflake.ID, typ int, parent snowflake.ID, pos int, name string) layoutChannel {
		return layoutChannel{ID: id, GuildID: guild, Type: typ, Position: pos, ParentID: parent, Name: name}
	}
	category := func(id snowflake.ID, pos int, name string) layoutChannel {
		return channel(id, typeCategory, 0, pos, name)
	}
	hidden := func(c layoutChannel) layoutChannel {
		c.Flags = flagObfuscated
		c.Name = "___hidden___"
		return c
	}
	const text, announcement, forum = 0, 5, 15
	shown := func(id snowflake.ID, name string) surface.LayoutChannel {
		return surface.LayoutChannel{ID: id.String(), Name: "#" + name, URL: channelURL(guild, id)}
	}
	const work snowflake.ID = 1000000000000000801

	for _, c := range []struct {
		name     string
		channels []layoutChannel
		want     []surface.LayoutGroup
	}{
		{
			// A stage channel is in the voice class: after every text
			// channel, whatever its position, and among the voice channels
			// by position.
			name: "stage channels sort with voice channels",
			channels: []layoutChannel{
				category(work, 0, "Work"),
				channel(1000000000000000810, text, work, 3, "general"),
				channel(1000000000000000811, typeVoice, work, 0, "lounge"),
				channel(1000000000000000812, typeStage, work, 1, "town-hall"),
				channel(1000000000000000813, typeVoice, work, 2, "pairing"),
				channel(1000000000000000814, forum, work, 4, "ideas"),
			},
			want: []surface.LayoutGroup{{ID: work.String(), Name: "Work", Channels: []surface.LayoutChannel{
				shown(1000000000000000810, "general"),
				shown(1000000000000000814, "ideas"),
				shown(1000000000000000811, "lounge"),
				shown(1000000000000000812, "town-hall"),
				shown(1000000000000000813, "pairing"),
			}}},
		},
		{
			// Within a class, a tie on position goes to the lower id,
			// compared as numbers (999 before 1000), not as text.
			name: "text channels tied on position sort by id",
			channels: []layoutChannel{
				category(work, 0, "Work"),
				channel(1000, text, work, 0, "c"),
				channel(999, announcement, work, 0, "b"),
				channel(1000000000000000820, text, work, 0, "d"),
				channel(5, forum, work, 0, "a"),
			},
			want: []surface.LayoutGroup{{ID: work.String(), Name: "Work", Channels: []surface.LayoutChannel{
				shown(5, "a"),
				shown(999, "b"),
				shown(1000, "c"),
				shown(1000000000000000820, "d"),
			}}},
		},
		{
			name: "voice and stage channels tied on position sort by id",
			channels: []layoutChannel{
				category(work, 0, "Work"),
				channel(1000, typeVoice, work, 1, "c"),
				channel(999, typeStage, work, 1, "b"),
				channel(1000000000000000830, typeStage, work, 1, "d"),
				channel(5, typeVoice, work, 1, "a"),
			},
			want: []surface.LayoutGroup{{ID: work.String(), Name: "Work", Channels: []surface.LayoutChannel{
				shown(5, "a"),
				shown(999, "b"),
				shown(1000, "c"),
				shown(1000000000000000830, "d"),
			}}},
		},
		{
			// The class decides before the id: a voice or stage channel
			// with a lower id still comes after a text channel tied with
			// it on position.
			name: "text before voice or stage when tied on position",
			channels: []layoutChannel{
				category(work, 0, "Work"),
				channel(1000000000000000843, text, work, 0, "general"),
				channel(1000000000000000841, typeVoice, work, 0, "lounge"),
				channel(1000000000000000842, typeStage, work, 0, "town-hall"),
			},
			want: []surface.LayoutGroup{{ID: work.String(), Name: "Work", Channels: []surface.LayoutChannel{
				shown(1000000000000000843, "general"),
				shown(1000000000000000841, "lounge"),
				shown(1000000000000000842, "town-hall"),
			}}},
		},
		{
			// Categories tied on position go to the lower id; the
			// channels in no category still come first.
			name: "categories tied on position sort by id",
			channels: []layoutChannel{
				category(1000, 0, "C"),
				category(999, 0, "B"),
				category(1000000000000000850, 0, "D"),
				category(5, 0, "A"),
				channel(1000000000000000851, text, 1000, 0, "in-c"),
				channel(1000000000000000852, text, 999, 0, "in-b"),
				channel(1000000000000000853, text, 1000000000000000850, 0, "in-d"),
				channel(1000000000000000854, text, 5, 0, "in-a"),
				channel(1000000000000000855, text, 0, 9, "lobby"),
			},
			want: []surface.LayoutGroup{
				{Channels: []surface.LayoutChannel{shown(1000000000000000855, "lobby")}},
				{ID: "5", Name: "A", Channels: []surface.LayoutChannel{shown(1000000000000000854, "in-a")}},
				{ID: "999", Name: "B", Channels: []surface.LayoutChannel{shown(1000000000000000852, "in-b")}},
				{ID: "1000", Name: "C", Channels: []surface.LayoutChannel{shown(1000000000000000851, "in-c")}},
				{ID: "1000000000000000850", Name: "D", Channels: []surface.LayoutChannel{shown(1000000000000000853, "in-d")}},
			},
		},
		{
			// A category the bot may not view is shown, with a blank name,
			// when it holds a channel the bot may view; one that holds only
			// channels the bot may not view is left out.
			name: "obfuscated categories",
			channels: []layoutChannel{
				hidden(category(1000000000000000860, 0, "")),
				channel(1000000000000000861, text, 1000000000000000860, 0, "visible"),
				hidden(channel(1000000000000000862, text, 1000000000000000860, 1, "")),
				hidden(category(1000000000000000863, 1, "")),
				hidden(channel(1000000000000000864, text, 1000000000000000863, 0, "")),
				hidden(channel(1000000000000000865, typeVoice, 1000000000000000863, 1, "")),
				category(1000000000000000866, 2, "Open"),
				channel(1000000000000000867, text, 1000000000000000866, 0, "open"),
			},
			want: []surface.LayoutGroup{
				{ID: "1000000000000000860", Name: "", Channels: []surface.LayoutChannel{shown(1000000000000000861, "visible")}},
				{ID: "1000000000000000866", Name: "Open", Channels: []surface.LayoutChannel{shown(1000000000000000867, "open")}},
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newGuildLayout()
			for _, ch := range c.channels {
				g.channels[ch.ID] = ch
			}
			d := &Driver{guilds: map[snowflake.ID]*guildLayout{guild: g}}
			// The cases list tied channels out of the expected order, so a
			// tie the comparators did not break shows in the result. Layout
			// also reads them out of a map, whose order may differ from call
			// to call: ask many times, so no lucky order hides it.
			for range 64 {
				got, err := d.Layout(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got.Groups, c.want) {
					t.Fatalf("the layout is\n%+v\nwant\n%+v", got.Groups, c.want)
				}
			}
		})
	}
}
