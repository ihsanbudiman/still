# GitHub

Still shows branches, pull requests and checks on each issue, and can move issues when code moves. This guide is for the workspace administrator. The integration is off until you connect a GitHub App.

## Before you start

- Someone who can create and install a GitHub App for your organization or account.
- `STILL_TOTP_KEY` set on the server. `make up` creates it. Still uses it to encrypt the App private key and webhook secret.
- Outgoing HTTPS from the app container to `api.github.com`. Nothing has to reach Still from outside unless you want webhooks.

## Connect

1. Open **Workspace settings → GitHub** (`/admin/github`). The page lists the steps and shows your webhook URL.
2. In GitHub, open your organization’s **Settings → Developer settings → GitHub Apps → New GitHub App**.
3. Set these repository permissions and leave the rest at **No access**:

   | Permission      | Access         | Why                                               |
   | --------------- | -------------- | ------------------------------------------------- |
   | Contents        | Read and write | Read branches, and create one when a person asks  |
   | Pull requests   | Read and write | Show pull requests and open draft pull requests for agents |
   | Checks          | Read-only      | Show check results                                |
   | Commit statuses | Read-only      | Show results from CI tools that use the older API |
   | Metadata        | Read-only      | Added by GitHub                                   |

4. Set up the webhook, or turn **Active** off. See [Webhook or polling](#webhook-or-polling).
5. Create the App, copy its **App ID** and generate a **private key**. GitHub downloads a `.pem` file.
6. Install the App on only the repositories Still should use.
7. Back in Still, enter the App ID, private key and optional webhook secret. Still checks them with GitHub before saving.

GitHub has no permission that allows only branch creation, so **Contents: Read and write** covers all code in the installed repositories. Still uses it only to create a branch from an issue or for a delegated agent. **Pull requests: Read and write** shows pull requests and lets Still open draft pull requests for delegated agents; Still never merges or approves them. Protect important branches in GitHub so that the App cannot push to them.

Delegated agents use the same App and linked repositories. See the [Agents guide](agents.md) for profiles, delegation and limits.

## Link repositories to projects

On the same page, choose **Add project** for each repository. A repository can belong to several projects, for example when one codebase serves more than one team, and a project can have several repositories. Still matches issues, moves them and creates branches separately for each project.

**Base branch** is the branch that counts as merged, normally `main`. Each project has its own base branch for the same repository. Unlinking a project removes only the branches and pull requests Still stored for that project; other projects keep theirs. Nothing changes on GitHub.

If a repository is also linked to private projects you cannot open, Still shows only how many. You can still add and remove your own projects, and the hidden links stay as they are.

## How issues are matched

Put the issue key in the **branch name** or **pull request title**, for example `WEB-42-fix-login`. Upper and lower case both work. Still ignores commit messages and pull request descriptions, so mentioning an issue there does not link it.

Members can choose **Create branch** on an issue. Still suggests a name with the key and creates it from the base branch.

## Move issues automatically

A project administrator sets rules in **Project settings → GitHub**. All rules start off.

| When this happens on GitHub              | Still moves the issue only if                                                   |
| ---------------------------------------- | ------------------------------------------------------------------------------- |
| A branch is created                      | The issue has not been started                                                  |
| A pull request is opened                 | The new status is further along, and the issue is not done                      |
| A pull request is merged                 | It was merged into the base branch, and the new status is further along         |
| A pull request is closed without merging | The issue is in progress and has no other open pull request, not counting forks |

- Only the last rule can move an issue backwards.
- Pull requests from forks appear on the issue but never move it. Epics do not move.
- The first check after linking a repository only records what is there. Old pull requests do not move anything, also when you create the matching issue later, and turning a rule on later does not replay past events.
- Moves appear in history, burndown, sprints and Inbox like any other move, marked **through GitHub**. They are recorded under the person who last saved the rules.
- Deleting a status removes the rules that use it.

## Webhook or polling

Still works without a webhook. It checks each linked repository every minute.

A webhook makes updates faster and uses fewer GitHub requests. Use one only if GitHub can reach your server over HTTPS:

- **Webhook URL:** copy it from the GitHub page in Still. It ends in `/api/v1/github/webhook` and uses `APP_ORIGIN`.
- **Content type:** `application/json`.
- **Secret:** a long random value. Enter the same value in Still. Without a saved secret, Still refuses all deliveries.
- **Events:** Create, Delete, Push, Pull request, Check suite, Status.

A delivery never changes an issue by itself. It only tells Still to check GitHub sooner. While deliveries keep arriving, Still slows its regular check to every 10 minutes. If they stop for 24 hours, it goes back to every minute.

If your proxy exposes only part of Still, allow `POST /api/v1/github/webhook` and request bodies up to 25 MB.

## Change or disconnect

- **New private key:** choose **Edit credentials** and paste it. Leave a field empty to keep the saved value. Delete the old key in GitHub afterwards.
- **Different App:** entering another App ID needs its private key. It removes the old App’s repository links and webhook secret. Project rules stay.
- **Disconnect:** removes the saved credentials, repository links, branches and pull requests from Still. Project rules and issue history stay. The App stays installed on GitHub until you remove it there.

## Problems

| What you see                       | What to do                                                                                                   |
| ---------------------------------- | ------------------------------------------------------------------------------------------------------------ |
| A repository is missing            | Install the App on it in GitHub, then choose **Refresh repositories**. Still also checks hourly.             |
| GitHub refused the App             | Check the App ID and private key, and that the App is still installed.                                       |
| Create branch fails                | Check that **Contents** is **Read and write** and that the new permission was accepted for the installation. |
| Agent cannot open a draft pull request | Check that **Pull requests** is **Read and write** and accepted for the installation, and that the repository is linked to the project. |
| Webhook deliveries fail with `401` | The secret or App does not match. Save the same secret in both places.                                       |
| An issue did not move              | Check that the rule is on, the key is in the branch or title, and the pull request is not from a fork.       |

After an error Still waits before it retries, from one minute up to an hour, and follows GitHub’s own rate limit when it gives one. Saving credentials retries at once.

## GitHub Enterprise Server

Set `STILL_GITHUB_API_URL` to the API address, for example `https://github.example.com/api/v3`, and restart. Leave it empty for GitHub.com. This has not been tried against a real Enterprise Server.

## Backups

The private key and webhook secret are in PostgreSQL, encrypted with `STILL_TOTP_KEY`. Keep that key with your backups. Still refuses to start if saved GitHub credentials cannot be decrypted with it.

A restored copy that can reach GitHub starts checking it straight away and applies the rules to its own issues. It does not write to GitHub. Block outgoing traffic while you validate a restored copy.
