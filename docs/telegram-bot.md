# Telegram bot

Use the standalone Telegram bot to follow and control an AFM run from a private
chat. The bot connects to **already running** AFM dashboards on the same host and
finds new ones by itself. It does not start runs.

## Start and connect

1. Create a bot with **@BotFather** in Telegram and keep its token private. Send
   your new bot a message in a private chat. Before starting the bot, obtain your
   numeric Telegram user ID from the `from.id` field in the Bot API's
   `getUpdates` response. For example, after putting the BotFather token in a
   shell variable without echoing it:

   ```bash
   read -r -s -p 'Bot token: ' TELEGRAM_BOT_TOKEN; echo
   export TELEGRAM_BOT_TOKEN
   printf 'url = "https://api.telegram.org/bot%s/getUpdates"\nrequest = "POST"\n' "$TELEGRAM_BOT_TOKEN" | curl --silent --show-error --config -
   ```

   Check the `from.id` of **your** message, especially if the response contains
   several updates. Run this before the bot starts polling; Telegram updates may
   already have been consumed once it is running.

2. Start AFM with its dashboard in one terminal. The example uses port `9876`:

   ```bash
   afm run --port 9876
   ```

3. From the root of an AFM source checkout, start the bot in another terminal on
   the same host (Go must be installed):

   ```bash
   ./runbot.sh
   ```

   The launcher reads `~/.afm/secrets/telegram-bot-token` and uses the positive
   private-chat ID in `~/.afm/secrets/telegram-chat-id` as the allowed user ID,
   sharing the notifier's existing files. Trailing line endings are stripped.
   `TELEGRAM_BOT_TOKEN`, `TELEGRAM_ALLOWED_USER_IDS`, and `TELEGRAM_CHAT_ID` can
   override the file values. A group chat ID cannot be used as a user ID; set
   `TELEGRAM_ALLOWED_USER_IDS` explicitly if your notifier sends to a group.
   To read another secrets directory, set `AFM_TELEGRAM_SECRETS_DIR`.

   To supply the credentials through the environment instead, replace
   `123456789` with your own numeric user ID; separate multiple allowed IDs with
   commas:

   ```bash
   export TELEGRAM_ALLOWED_USER_IDS=123456789
   read -r -s -p 'Bot token: ' TELEGRAM_BOT_TOKEN; echo
   export TELEGRAM_BOT_TOKEN
   ./runbot.sh
   ```

   The launcher supplies both required environment variables. The bot ignores
   group chats and messages from IDs outside the allowlist. It listens on `127.0.0.1:8080` for
   local registration and health checks. `GET http://127.0.0.1:8080/healthz`
   returns `ok` while the listener is up.

4. Wait a few seconds: the bot finds the run in `~/.afm/active-runs`, where AFM lists
   its running processes, and pins a card with its stages. A new run is selected for you
   when the one you followed is finished, gone or offline and you are not typing an answer;
   otherwise the bot offers a **Выбрать** button. To connect a dashboard that is not in that list, for
   example one started under another home directory, send `/connect 9876` with the dashboard
   port. It is distinct from the bot's port.

Alternatively, a local process can register the dashboard without a Telegram
command:

```bash
curl --fail-with-body --request POST http://127.0.0.1:8080/v1/runs/register \
  --header 'Content-Type: application/json' \
  --data '{"dashboard_port":9876}'
```

The endpoint accepts requests from loopback only, requires JSON, and returns a
`run_key`, `label`, and `dashboard_port`. Registration does not select a run in a
Telegram user's chat; use `/runs` to select it. The bot's `--port` flag changes
its local listener (default `8080`); `--store` changes its durable state file
(default `~/.afm/telegram-bot/state.json`). For example, run
`./runbot.sh --port 8081 --store /path/to/bot-state.json` from the repository
root and change the local registration URL accordingly. Use one bot process
per state file.

## Work from Telegram

Type `/` to see the menu of commands:

| Command | What it opens |
|---|---|
| `/status` | The card of the selected run, sent again and pinned |
| `/inbox` | Items needing attention; switch between **Важное** and **Все беседы** |
| `/runs` | Connected runs; select another run with its button |
| `/agents` | Participants and recipient selection for the selected run |
| `/connect PORT` | Register and select a local dashboard |
| `/cancel` | Discard the current text entry |
| `/help` | How to use the bot |

**The pinned card** lists the stages of the selected run and follows it without
notifications: 🟢 working, 🟡 waiting for you, 🔵 waiting for other agents, ✅ done, 🔴 failed,
⏸ paused, ⚪ not started. The bot checks the run every few seconds. If you delete the card, the bot sends and
pins a new one at the next change; `/status` does it at once.

**Notifications** come with sound when a run needs you or changes its fate: a question, a plan
waiting for approval, a failed stage, a message addressed to you, the end of a run. Other
messages of agents arrive silently. Messages a run had before the bot connected are not sent; open them
from `/inbox`. If a run stops answering before the bot sees its result, the bot says that the connection is lost.

**Reply to a message** in Telegram to answer it: a reply to a question answers the
question, a reply to an agent goes to its conversation, a reply to a message of a stage
discussion goes to that discussion. A reply to a plan becomes a revision, which you
confirm with a button. Other messages of the bot cannot be answered: it says so and sends nothing.

**Reactions** on your message show its delivery: 👀 the bot got it, 👍 AFM accepted it, 👎 it
was not delivered; a message with the reason and your text follows. A message that stays at 👀 is queued or its result
is still being checked. The bot does not react to commands.

Lists and selections update in the same message, and a button press that
finishes something leaves its outcome in place of the buttons, for example **✅ Merge**.
A question answered in the dashboard is marked the same way.

You can also mention reachable agents by `@alias` in a message, or select several
recipients in `/agents` before composing. A plan of up to about 3000 characters is shown in
the message; a longer one comes as the file `plan.md` with its beginning in the caption. The
buttons under it approve the current plan or request a revision. A revision needs a separate
confirmation after you enter feedback. A question card offers the available answers and always a custom answer.
Stage controls offer **Pause** and **Continue** when that stage is eligible. **Add agent** uses an available AFM assistant profile and asks for
an instruction; a first message is optional. These actions require the
corresponding AFM capability and an active run.

Adding an agent has no message to react to, so it is reported by a card: queued (saved
locally, AFM has not accepted it), accepted, replied, failed, or unknown (the result is being
checked).
The bot stores outbound requests and retries eligible sends with the same
request ID after an uncertain result. For a question or stage action whose
outcome is uncertain, check the later bot notice and AFM history instead of
repeating it automatically.

## Connection and safety limits

The bot keeps a local binding to the dashboard port and the run's `started_at`
value, with the AFM run ID when supplied. If a different run takes over that
port, the old binding is invalidated and the new run is connected as a new one. A temporarily
unreachable dashboard appears as **Нет связи**, which is not proof that the run
finished. `/runs` and `/inbox` hide replaced runs and those unreachable for more than a day; after a week the
bot forgets them. Completed runs remain readable when the dashboard is available, but
write controls are disabled.

A button acts on the run it was sent for, even if you have selected another one since; the
bot then selects that run. Text of agents is shown with basic formatting (bold, code, lists, links).

Before sending an action, the bot re-reads the run, stage, question or plan as
appropriate. AFM's existing API has no atomic expected-run or expected-stage
condition on these writes, so this check cannot guarantee protection against a
change between the read and the write. Keep both services on the same host;
cross-host and Docker connection paths are not supported by this bot.
