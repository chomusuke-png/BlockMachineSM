# Block Machine

[![CI](https://github.com/chomusuke-png/BlockMachineSM/actions/workflows/ci.yml/badge.svg)](https://github.com/chomusuke-png/BlockMachineSM/actions/workflows/ci.yml)

**English** · [Español](README.es.md)

Create and manage Minecraft servers from a web panel or from the console, on Windows and Linux.

![The panel's home page with four servers](docs/img/en/dashboard.png)

- **Installs the server for you**: Paper, Fabric, Quilt, Forge, NeoForge, Arclight or Vanilla, with the Java each version needs.
- **Web panel**: live console, players, files, settings and resource use for all your servers in one place, also from your phone.
- **Worlds**: upload yours, create more, choose which one each server uses and change its rules.
- **Plugins and mods in one click**, from Hangar, Modrinth, SpigotMC and CurseForge.
- **Modrinth and CurseForge modpacks**, when you create the server or by uploading the file.
- **Chunky, LuckPerms, spark, BlueMap and voice chat** are managed from the panel, without typing commands.
- **Play with friends without opening ports**, using Playit or ngrok. Your own domain works too, and the panel can set it up and maintain it.
- **Recovers on its own**: if the server crashes, it restarts it and shows you what happened.
- **Backups**, manual or automatic, that only take up space for what changed and restore in one click.
- **Scheduled tasks**: restart, start, stop, back up or send commands whenever you want.
- **Several accounts**, with roles and permissions you define, and two-factor authentication.
- **Updates from the panel**, and goes back to the previous version if something goes wrong.
- **Make it yours**: themes, colors, fonts and background blocks.
- In English and Spanish.

## What it looks like

Creating a server:

![The steps to create a server, from its name to the review](docs/img/en/create.gif)

| Live console | Modpacks |
|:---:|:---:|
| ![Live console](docs/img/en/console.png) | ![Modpacks](docs/img/en/modpacks.png) |

| Worlds | Plugins |
|:---:|:---:|
| ![Worlds](docs/img/en/worlds.png) | ![Plugins](docs/img/en/plugins.png) |

| Players | Themes and backgrounds |
|:---:|:---:|
| ![Players](docs/img/en/players.png) | ![Themes and backgrounds](docs/img/en/themes.png) |

## Getting started

1. Download the program for your system from [Releases](../../releases) and put it in an empty folder. You don't need to install Java or anything else.
2. Open a terminal in that folder and start the panel:

   ```bash
   # Windows
   .\msm-windows-amd64.exe serve

   # Linux
   chmod +x msm-linux-amd64
   ./msm-linux-amd64 serve
   ```

3. Go to `http://127.0.0.1:8080` and create your account with the code shown in the terminal.
4. Choose **New instance** and follow the steps.

The servers run while the panel is open. `Ctrl+C` in the terminal saves the worlds and shuts them down.

Prefer the console? Run the program without `serve` to use the [menu](docs/console-menu.md).

> The executable and the commands are called `msm` because the program used to be named Minecraft Server Manager.

## Documentation

The guides are only in Spanish for now.

- [The web panel](docs/web-panel.md): what you can do, worlds, integrations, users and permissions
- [Remote access](docs/remote-access.md): open the panel from your phone or another computer
- [The console menu](docs/console-menu.md)
- [Server types](docs/server-types.md): which one to choose and which versions are available
- [Backups](docs/backups.md): what they include, how to restore them and where they are stored
- [Tunnels](docs/tunnels.md): Playit and ngrok
- [Your own domain](docs/own-domain.md): join with `survival.yourdomain.com`
- [Configuration](docs/configuration.md): `config.json` and the files the program creates
- [What it does automatically](docs/automation.md): client mods, crashes, Java and updates
- [Development](docs/development.md): build from source
- [Planned features](docs/pending-features.md)

## AI assistance

This program was made with the help of AI tools for programming, research, bug fixing and testing.

The concept, features and overall design are my own. I also test the program myself with real servers. If something breaks or doesn't feel right, [let me know](https://github.com/chomusuke-png/BlockMachineSM/issues) and I'll look into it!

## Credits

- Icon: [cubo-de-hierba-minecraft](https://icons8.com/icon/XfjNd4vkhBBy/cubo-de-hierba-minecraft), by [Icons8](https://icons8.com).
- Panel font: [Monocraft](https://github.com/IdreesInc/Monocraft), by Idrees Hassan, under the [SIL Open Font License 1.1](web/public/fonts/Monocraft-LICENSE.txt).
- Other fonts to choose from, under the same license: [Atkinson Hyperlegible](https://www.brailleinstitute.org/freefont/), by the Braille Institute ([text](web/public/fonts/Atkinson-LICENSE.txt)), [Pixelify Sans](https://github.com/eifetx/Pixelify-Sans), by The Pixelify Sans Project Authors ([text](web/public/fonts/PixelifySans-LICENSE.txt)), [JetBrains Mono](https://github.com/JetBrains/JetBrainsMono), by JetBrains ([text](web/public/fonts/JetBrainsMono-LICENSE.txt)), [VT323](https://fonts.google.com/specimen/VT323), by Peter Hull ([text](web/public/fonts/VT323-LICENSE.txt)).

## License

MIT, see [LICENSE.md](LICENSE.md).
