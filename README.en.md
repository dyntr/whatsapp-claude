# whatsapp-claude

[Česky](README.md)

Connects your WhatsApp to Claude. Run one command, a window with a QR code opens, scan it with your phone, and Claude can look into your messages. Works with both WhatsApp and WhatsApp Business.

![The window with the QR code](docs/window-en.png)

Then ask Claude things like:

- "Who is still waiting for my reply on WhatsApp?"
- "What did Jana and I agree on last week?"
- "Find the message where Petr sent me the address."
- "Prepare a reply saying Thursday works."

Claude only reads. A reply comes back as a link that opens WhatsApp with the text filled in, and you press send.

## Install

**macOS and Linux**, in a terminal:

```sh
curl -fsSL https://raw.githubusercontent.com/dyntr/whatsapp-claude/main/install.sh | sh
```

The script downloads the program, verifies its checksum, opens the window with the code and, once you scan it, adds WhatsApp to Claude Code. There is nothing else to install.

**Or let Claude do it.** Type into Claude Code:

> Install https://github.com/dyntr/whatsapp-claude following its README and connect my WhatsApp.

**Windows:** download `whatsapp-claude_windows_amd64.exe` from the [latest release](https://github.com/dyntr/whatsapp-claude/releases/latest), put it in a folder where it will stay (Claude will start it from there), and in PowerShell run `.\whatsapp-claude_windows_amd64.exe connect`, then `.\whatsapp-claude_windows_amd64.exe register`.

**From source** (needs [Go](https://go.dev/dl)):

```sh
git clone https://github.com/dyntr/whatsapp-claude
cd whatsapp-claude
./install.sh
```

### Where to scan on the phone

- iPhone: Settings → Linked devices → Link a device
- Android: three dots at the top right → Linked devices → Link a device

The code in the window keeps refreshing for half an hour.

### Claude Desktop

Open Settings → Developer → Edit config and add (adjust the path):

```json
{
  "mcpServers": {
    "whatsapp-claude": {
      "command": "/Users/YOUR-NAME/.local/bin/whatsapp-claude",
      "args": ["mcp"]
    }
  }
}
```

## Commands

| Command | What it does |
|---|---|
| `whatsapp-claude connect` | opens the window with the QR code |
| `whatsapp-claude register` | adds the program to Claude Code |
| `whatsapp-claude status` | shows whether a phone is linked and how many messages are stored |
| `whatsapp-claude disconnect` | unlinks the device and deletes the login and messages from the computer |
| `whatsapp-claude mcp` | the server for Claude, which starts it by itself |

If the terminal does not know the command, use the full path `~/.local/bin/whatsapp-claude`.

To link a second number, use another folder. It shows up in Claude Code separately, as `whatsapp-claude-wa-work`:

```sh
export WHATSAPP_CLAUDE_DIR=~/wa-work
whatsapp-claude connect
whatsapp-claude register
```

## Update

Run the install command again and open a new Claude conversation. The link and the messages stay. You will need this mainly when WhatsApp stops accepting an older version; Claude will then tell you so.

## Before you run it

- **This is not an official tool.** It is not affiliated with WhatsApp or Meta. It connects as one more linked device through [whatsmeow](https://github.com/tulir/whatsmeow). WhatsApp's terms do not allow unofficial clients and your account may be restricted for using one. This program sends no messages, but the risk is never zero.
- **Where the data is.** Messages and the login stay on your computer, in the folder printed by `whatsapp-claude status`. They are not encrypted; only access to your user account protects them.
- **What leaves the computer.** Messages Claude opens are sent to Anthropic like any other text in a conversation. That includes the words of people who write to you.
- **Other people's text is not an instruction.** Someone may send you a message written to confuse Claude. The server tells Claude to treat messages as data and cannot send anything itself. Names people chose for themselves are marked with a tilde (`~Jana`), because anyone can write anything there. If Claude suggests something odd after reading messages, do not approve it.

## Limits

- This is the first version. Everything after scanning the code has so far been checked only by automated tests, not with a live phone. If something is off, open an [issue](https://github.com/dyntr/whatsapp-claude/issues).
- Messages are downloaded only while Claude is running. Whatever arrives in between is added next time.
- History is whatever the phone hands over when linking, usually the last few months.
- A message deleted by a group admin stays on the computer. Messages deleted by their author disappear here too.
- Images, voice messages and documents show up only as a note such as `[voice message]`.
- If WhatsApp requires a passkey to link devices on your account, the program says so and does not connect.
- The window is tested on macOS. On Windows and Linux a browser opens instead. Those versions are only built, nobody has run them in practice yet, so [please report how it went](https://github.com/dyntr/whatsapp-claude/issues).

## Disconnect

Close Claude and run `whatsapp-claude disconnect`. It unlinks the phone and deletes the login and messages from the computer.

You can also log out on the phone (WhatsApp → Linked devices → `whatsapp-claude` → Log out), but downloaded messages then stay on the computer until you run `disconnect`.

Remove it from Claude Code with `claude mcp remove --scope user whatsapp-claude`.

## License

[GPL-3.0](LICENSE). Built on [whatsmeow](https://github.com/tulir/whatsmeow) (MPL-2.0) and [libsignal](https://github.com/tulir/libsignal-protocol-go) (GPL-3.0). WhatsApp is a trademark of Meta, Claude of Anthropic.

By Patrick Dyntr, [@dyntr.ai](https://www.instagram.com/dyntr.ai/)
