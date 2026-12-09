# T146 decisions (LAUN-290): Markdown toolbar and slash menu

First slice of the rich editor ticket. The box stays a plain `<textarea>` and the
stored value stays Markdown, so the API, the MCP tools, the move bundle and the
renderer are unchanged. A person who never uses the toolbar sees no difference.
Choices the ticket left open are marked (choice). T145 is taken by LAUN-273
(sub-initiatives); this is the next number.

## What was built

1. **No editor library.** (choice) The ticket asked to pick a library by licence
   and bundle size. A rich-text editor (ProseMirror, Tiptap, Lexical) holds its own
   document model and must convert it to Markdown and back. Every conversion is a
   place where text can change that the writer did not touch, and the ticket's own
   acceptance line is "plain text round-trips unchanged". A textarea with text edits
   has no conversion step that could rewrite text; the edits change only the range
   the writer asked for (the tests cover the edits listed in 2, not every input). No new npm dependency, so nothing is added to `THIRD_PARTY_NOTICES.md`.
   A library can still come later behind the same `useMarkdownTools` seam.
2. **Pure edits.** `web/src/lib/markdownEdit.ts` holds the edits as functions from
   `{value, start, end}` to `{value, start, end}`: wrap (bold, italic, strike, code),
   line blocks (bullet, numbered, checklist, quote, headings), code block, link,
   table, divider, and list continuation on Enter. They read no DOM and make no HTML.
   The tests feed the RETURNED selection back in: a bold wrap, a quote, a checklist,
   inline code and a code block applied twice give back the exact original text. Two
   spans are never read as one (`**a** and **b**` is wrapped again, not unwrapped).
   A code block always fences WHOLE lines (a mid-line selection is widened to its
   lines), so the fence lines are the only text added and the unwrap is exact; the
   unwrap works from the returned selection, from a caret in the body, and from a
   selection that holds both fence lines. A collapsed caret stays collapsed after a
   block edit. Table and divider go AFTER the selected line and never replace text;
   a divider under a text line gets a blank line first (else it is a heading). A
   number prefix is one to three digits (`2024. Great year` is text).
3. **The hook.** `web/src/ui/MarkdownTools.tsx` (`useMarkdownTools`) gives a
   `toolbar`, a `menu`, an `onKeyDown` and an `onSelect` for a textarea. It writes
   through the SAME setter the box already uses, so a retry key (comments), a draft
   (T62, T113) or the emoticon rule still sees every change. The edit goes through
   `document.execCommand('insertText')` (only the changed range), so Ctrl+Z in the
   browsers that keep a native undo stack for it undoes a toolbar edit as one step; the
   command fires the input event, so the box's own `onChange` sees it. When the command
   is missing or refuses (jsdom, a browser that dropped it) the hook writes the value
   through the setter and the native undo stack is cleared, as before. The command is
   deprecated but still shipped by all engines; it is the only way to keep native undo
   in a plain textarea. Undo was tested only with a stand-in for the command (the fallback and
   the call are tested; the real browser undo is not). It runs FIRST in the
   box's key handler; a key it handles stops there.
4. **Where.** The issue description editor, the new comment box (also a reply) and
   the comment edit box. Documents, the create dialogs, project and initiative
   updates keep their plain boxes (follow-up).

## Behaviour

5. **Toolbar.** `role="toolbar"`, one tab stop (arrow keys, Home and End move
   along it), every button has an `aria-label`. A button keeps focus and the
   selection in the textarea (`mousedown` is not taken). Colours are the existing
   tokens only, so the three themes and `themeContrast.test.ts` are unchanged.
6. **Shortcuts.** Ctrl or Cmd with B (bold) and I (italic), also with Caps Lock. K is NOT used: the
   command palette owns it.
7. **Slash menu.** A `/` word as the first thing on a line (up to 3 spaces of
   indent), outside a code fence, opens a listbox of ten commands (three
   headings, bullet, numbered, checklist, quote, code block, table, divider).
   Typing filters by id and by keyword; Arrow keys choose, Enter or Tab inserts,
   Escape closes it for that word and stops there, so Escape does NOT also cancel
   the description editor. A slash in the middle of a line (a URL, a path) never
   opens it. A screen reader hears the command count in a status line, and while the menu is
   open the textarea is a `combobox` (`aria-expanded`, `aria-controls`,
   `aria-activedescendant`). The keys read the LIVE caret of the box, so a fast Enter
   after typing picks the right command. Enter, Tab and the arrows ignore Ctrl, Meta and
   Alt (Cmd/Ctrl+Enter still sends), Shift+Tab moves focus, and a word that matches
   nothing shows no menu and does not trap Tab.
8. **Enter and the submit-key preference (T65).** When Enter would SEND the text
   (`isSubmitKey`), the editor does nothing with it. When Enter only makes a new
   line (Cmd/Ctrl+Enter mode, or Shift+Enter), it continues a list: a bullet, a
   number counted on, or a checklist item that starts unchecked. Enter on an
   empty item ends the list. With text right behind the caret after the marker
   (`- |foo`) Enter is a plain new line and the marker stays. A list Enter inserts
   its text in one edit that is not a typed space or line break, so a text emoticon
   just before that Enter is NOT converted (it converts on a typed space; known gap). Not inside a code fence, not with a selection, never
   while an input method composes (`isComposing`, keyCode 229).
9. **Safety.** The editor only inserts Markdown characters around the writer's
   own text, and typing plain text in the box leaves it unchanged (tests). It makes no HTML, uses no `dangerouslySetInnerHTML`, no inline script
   or style (the CSP is unchanged) and no network call. A link made around markup
   stays text and the renderer (`lib/markdown.tsx`, the one sanitising path) makes
   no element from it (test).

## Not built (open follow-ups on LAUN-290)

10. **@mentions** of users, issues, projects, documents and dates. They need a
    storage form (`[@name](launchpad://user/ID)` is the ticket's proposal), an
    autocomplete that lists only what the writer sees (T20), and a notification
    rule (T13: humans only, a muted issue notifies nobody). Each is a server
    decision; none is taken here.
11. **File and image paste or drop** into the editor (the existing presigned
    attachment flow, `useFileDrop`, stays as it is).
12. **Collapsible section** and a visual table editor. The table button inserts a
    Markdown table template only.
13. **Documents and the other boxes** (see 4), and a live preview.
