# Assistant

The **Assistant** app answers questions about the server with a language
model of your choice: why a service failed, what is using the disk, whether
last night's backup ran. It looks things up with tools that act as the
signed-in account, and asks before it changes anything.

## Choosing a provider

An administrator chooses the provider in the Assistant app, after
confirming who they are:

| Provider | API address | Key |
|---|---|---|
| Anthropic | Fixed | An Anthropic API key |
| Google Gemini | Fixed | A Gemini API key |
| OpenAI-compatible | Such as `https://api.openai.com/v1` or `https://openrouter.ai/api/v1` | The provider's key |
| A model on this server | Such as `http://localhost:11434/v1` for Ollama | Usually none |

**List models** asks the provider which models the key may use. KageOS
talks to providers over plain HTTPS with no SDK, and keeps the API key
encrypted. Plain `http://` is accepted only for a provider on this server.

The questions people ask, and what the tools find, are sent to that
provider; the app says so above every conversation. Choose a provider whose
terms suit that data, or run a model on the server itself. **Turn off**
forgets the provider and the key.

## Tools

The model is offered only the tools the person may use, with the same
access level the desktop asks for:

| Tool | Needs |
|---|---|
| System overview: CPU, memory, load, disks | Processes: read |
| Services with problems, a service's journal | Services: read |
| Containers and their logs | Docker: read |
| Sites and deployed apps | Sites: read |
| Backup plans and their last runs | Backups: read |
| Database servers and database sizes | Databases: read |
| Recent activity from the audit log | Audit: read |
| Start, stop or restart a service | Services: change |
| Start, stop or restart a container | Docker: change |
| Deploy an app | Sites: change |
| Run a backup plan | Backups: change |

Tools that change the server never run on their own. The conversation
shows what the model wants to do, such as "Restart nginx.service", with
**Approve** and **Decline**; nothing else can be sent until one is chosen.
Approved actions appear in the audit log as the person's, noted as
approved in the assistant, and every question is logged too.

The assistant has no tools that read arbitrary files, run commands or show
database contents.

## Access

Using the assistant needs the Assistant module, which admins and operators
have by default and viewers do not. Conversations are kept in memory for
two hours after their last message, are visible only to the account that
started them, and end when kaged restarts.
