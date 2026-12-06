package main

import (
	"fmt"
	"testing"
)

// The captured #1096 failure is a missing textarea, before any input is
// sent: https://github.com/yousan/hataori/actions/runs/46038290128/job/140639280731.
// This controlled DOM fixture exposes that same gap. It is not a capture of React scheduling
// and does not establish why the original mount had not finished.
func TestDashboardTerminalFocusWaitsForInputMount1096(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	for _, typing := range []string{"on", "off"} {
		t.Run(typing, func(t *testing.T) {
			b.t = t
			// An inactive pane already has an input. The active wrapper is
			// present, with its final typing permission, but has no input yet.
			b.eval(fmt.Sprintf(`(() => {
				document.body.innerHTML = '<div class="pane"><div class="terminal-view"><textarea id="inactive"></textarea></div></div>' +
					'<div class="pane active"><div class="terminal-view" data-typing="%s"></div></div>';
				window.mountChecks1096 = 0;
				window.inputEvents1096 = 0;
				document.body.oninput = () => window.inputEvents1096++;
				return true;
			})()`, typing), nil)
			b.until("the active wrapper before xterm mounts", fmt.Sprintf(`document.querySelector('.pane.active .terminal-view')?.dataset.typing === %q && !document.querySelector('.pane.active textarea')`, typing))
			// Release the mount only after the helper actually observes the
			// missing input. A microtask runs after that lookup's evaluation;
			// no elapsed-time delay or concurrent browser command is needed.
			b.eval(`(() => {
				const query = document.querySelector.bind(document);
				document.querySelector = function(selector) {
					const found = query(selector);
					if (selector === '.pane.active .terminal-view textarea' && !found) {
						window.mountChecks1096++;
						document.querySelector = query;
						queueMicrotask(() => {
							const input = document.createElement('textarea');
							input.id = 'mounted1096';
							query('.pane.active .terminal-view').append(input);
						});
					}
					return found;
				};
				return true;
			})()`, nil)
			focusTerminal(b)
			var got struct {
				Missing, Input                  int
				Active, Typing, Value, Inactive string
			}
			b.eval(`({missing: window.mountChecks1096, input: window.inputEvents1096,
				active: document.activeElement.id, typing: document.querySelector('.pane.active .terminal-view').dataset.typing,
				value: document.querySelector('#mounted1096').value, inactive: document.querySelector('#inactive').value})`, &got)
			if got.Missing != 1 || got.Input != 0 || got.Active != "mounted1096" || got.Typing != typing || got.Value != "" || got.Inactive != "" {
				t.Fatalf("focus after controlled input mount: %+v", got)
			}
		})
	}
}
