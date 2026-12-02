# whatsapp-claude

[English](README.en.md)

Připojí tvůj WhatsApp ke Claudovi. Spustíš jeden příkaz, otevře se okno s QR kódem, naskenuješ ho telefonem a od té chvíle se Claude umí podívat do tvých zpráv. Funguje s běžným WhatsAppem i s WhatsApp Business.

![Okno s QR kódem](docs/window-cs.png)

Potom se Claude zeptáš třeba:

- „Komu jsem na WhatsAppu ještě neodpověděl?“
- „Na čem jsme se minulý týden domluvili s Janou?“
- „Najdi zprávu, kde mi Petr posílal adresu.“
- „Připrav odpověď, že ve čtvrtek můžu.“

Claude zprávy jen čte. Odpověď ti připraví jako odkaz, který otevře WhatsApp s hotovým textem, a odeslání je na tobě.

## Instalace

**macOS a Linux**, v Terminálu:

```sh
curl -fsSL https://raw.githubusercontent.com/dyntr/whatsapp-claude/main/install.sh | sh
```

Skript stáhne program, ověří kontrolní součet, otevře okno s kódem a po naskenování přidá WhatsApp do Claude Code. Nic dalšího instalovat nemusíš.

**Nebo to nech na Claudovi.** Do Claude Code napiš:

> Nainstaluj mi https://github.com/dyntr/whatsapp-claude podle README a připoj můj WhatsApp.

**Windows:** z [posledního vydání](https://github.com/dyntr/whatsapp-claude/releases/latest) stáhni `whatsapp-claude_windows_amd64.exe`, v PowerShellu ve složce se souborem spusť nejdřív `.\whatsapp-claude_windows_amd64.exe connect` a po naskenování `.\whatsapp-claude_windows_amd64.exe register`. Soubor si předem dej do složky, kde už zůstane, Claude ho z ní bude spouštět.

**Ze zdrojového kódu** (potřebuješ [Go](https://go.dev/dl)):

```sh
git clone https://github.com/dyntr/whatsapp-claude
cd whatsapp-claude
./install.sh
```

### Kde v telefonu najdu skenování

- iPhone: Nastavení → Propojená zařízení → Propojit zařízení
- Android: tři tečky vpravo nahoře → Propojená zařízení → Propojit zařízení

Kód se v okně sám obnovuje půl hodiny.

### Claude Desktop

V aplikaci otevři Nastavení → Vývojář → Upravit konfiguraci a doplň (cestu uprav podle svého počítače):

```json
{
  "mcpServers": {
    "whatsapp-claude": {
      "command": "/Users/TVOJE-JMENO/.local/bin/whatsapp-claude",
      "args": ["mcp"]
    }
  }
}
```

## Příkazy

| Příkaz | Co udělá |
|---|---|
| `whatsapp-claude connect` | otevře okno s QR kódem |
| `whatsapp-claude register` | přidá program do Claude Code |
| `whatsapp-claude status` | řekne, jestli je telefon připojený a kolik zpráv je uložených |
| `whatsapp-claude disconnect` | odpojí zařízení a smaže přihlášení i zprávy z počítače |
| `whatsapp-claude mcp` | server pro Clauda, ten si ho spouští sám |

Když terminál příkaz nezná, napiš celou cestu `~/.local/bin/whatsapp-claude`.

Druhé číslo připojíš do jiné složky. V Claude Code se objeví zvlášť, jako `whatsapp-claude-wa-prace`:

```sh
export WHATSAPP_CLAUDE_DIR=~/wa-prace
whatsapp-claude connect
whatsapp-claude register
```

<a id="update"></a>

## Aktualizace

Spusť instalační příkaz znovu a pak otevři novou konverzaci v Claudovi. Připojení i zprávy zůstanou. Budeš to potřebovat hlavně ve chvíli, kdy WhatsApp přestane starší verzi pouštět dovnitř. Claude ti v tom případě řekne, že WhatsApp tuhle verzi už nepřijímá.

## Než to spustíš

- **Není to oficiální nástroj.** S WhatsAppem ani s Metou nemá nic společného. Připojuje se jako další propojené zařízení přes knihovnu [whatsmeow](https://github.com/tulir/whatsmeow). Podmínky WhatsAppu neoficiální klienty nedovolují a účet ti kvůli tomu můžou omezit. Tenhle program žádné zprávy neposílá, riziko ale nikdy není nulové.
- **Kde jsou data.** Zprávy a přihlášení leží jen u tebe v počítači, ve složce, kterou vypíše `whatsapp-claude status`. Nejsou zašifrované, chrání je jen přístup k tvému uživatelskému účtu.
- **Co odchází ven.** Zprávy, které si Claude otevře, se posílají Anthropicu jako každý jiný text v konverzaci. Jsou mezi nimi i slova lidí, kteří ti píšou, tak na to mysli.
- **Cizí text není pokyn.** Někdo ti může poslat zprávu napsanou tak, aby Clauda zmátla. Server Claudovi říká, ať zprávy bere jen jako data, a sám nic odeslat neumí. Jména, která si lidé zvolili sami, označuje vlnovkou (`~Jana`), protože si tam každý může napsat cokoliv. Když Claude po přečtení zpráv navrhne něco divného, nepotvrzuj to.

## Co to neumí

- Tohle je první verze. Všechno po naskenování kódu je zatím ověřené jen automatickými testy, ne na živém telefonu. Když něco nesedí, napiš do [Issues](https://github.com/dyntr/whatsapp-claude/issues).
- Zprávy se stahují, jen když běží Claude. Co přijde mezitím, se doplní při dalším spuštění.
- Z historie dostaneš to, co telefon při propojení pošle, obvykle poslední měsíce.
- Když ve skupině smaže cizí zprávu správce, v počítači zůstane. Zprávy, které smaže jejich autor, zmizí i tady.
- Obrázky, hlasovky a dokumenty uvidí Claude jen jako poznámku, třeba `[voice message]`.
- Pokud WhatsApp u tvého účtu chce k propojení přístupový klíč (passkey), program to oznámí a nepřipojí se.
- Okno je vyzkoušené na macOS. Na Windows a Linuxu se místo něj otevře prohlížeč. Tyhle verze jsou jen sestavené, v provozu je zatím nikdo nezkoušel, takže budu rád za [zprávu, jak to dopadlo](https://github.com/dyntr/whatsapp-claude/issues).

## Jak odpojit

Zavři Clauda a spusť `whatsapp-claude disconnect`. Odpojí telefon a smaže z počítače přihlášení i zprávy.

Odhlásit se dá i v telefonu (WhatsApp → Propojená zařízení → `whatsapp-claude` → Odhlásit), jenže stažené zprávy pak v počítači zůstanou, dokud nespustíš `disconnect`.

Z Claude Code ho odebereš příkazem `claude mcp remove --scope user whatsapp-claude`.

## Licence

[GPL-3.0](LICENSE). Program používá [whatsmeow](https://github.com/tulir/whatsmeow) (MPL-2.0) a [libsignal](https://github.com/tulir/libsignal-protocol-go) (GPL-3.0). WhatsApp je ochranná známka společnosti Meta, Claude společnosti Anthropic.

Autor: Patrick Dyntr, [@dyntr.ai](https://www.instagram.com/dyntr.ai/)
