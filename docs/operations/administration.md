# Administer Still

Still runs one workspace. An administrator can open **Workspace settings** before creating any projects. On narrow screens choose a page from **Settings section**. The profile menu opens **Account security** for every role.

## Start with two administrators

1. Run `make up` and `make bootstrap` once, then sign in. Store the initial password securely. The terminal prompt hides it.
2. In **General**, set the workspace name, IANA time zone and first day of the week. The initial defaults are Asia/Jakarta and Monday. Timeline follows these preferences. New sprints start with the workspace time zone and saved sprints keep their own. The deployment controls the origin.
3. In **People**, choose **Invite**, enter the verified recipient’s email and choose a role. Share the resulting private link directly over an approved channel. It expires in 72 hours and works once. **Resend** invalidates the old link. **Revoke** cancels it. Still has no email delivery service.
4. Give a second trusted administrator access to each private project they will manage. Confirm that both administrators can sign in independently before requiring two-step sign-in.

## Account security

When you return to a tab, Still checks which account is signed in before showing the workspace again. Leave the tab open to preserve work in progress. An expired session returns you to sign-in. A change of account, workspace, role or permissions starts a fresh view and drops the previous account’s drafts.

If **Check your session** appears, read the message before retrying.

- **Could not verify your session.** Restore the connection and choose **Retry**.
- **An account change is still pending.** Wait for the original submission to finish. Choose **Retry** if the prompt stays open. A check that times out after 15 seconds leaves the submission running. Browsers with Web Locks can wait for a change in another tab at the same address. Other browsers can only wait for changes in the current tab.

In the profile menu, choose **Account security**. Enter the current password to set up an authenticator. Scan the local QR code or enter its setup key, then confirm with the password and a fresh six-digit code. Store the ten recovery codes separately from the authenticator. After dismissal the app cannot display the same list again.

Each recovery code can substitute for a single authenticator code. A time step can only be used once. If you just used the app code, wait for a fresh one. Setup and sign-in challenges expire in five minutes. Changing the password, enabling or disabling two-step sign-in, or replacing recovery codes ends other sessions. Keep at least one unused recovery code. If you lose both factors, a password reset alone cannot regain access. Keep another administrator available and preserve the authenticator encryption key.

To replace a lost phone, sign in with a recovery code and immediately open **Account security** → **Replace authenticator**. Even under mandatory two-step sign-in, this session can start replacement for five minutes with your password. After that window, provide a current app code or another unused recovery code as well. Enter the password and a code from your new app to finish. The old authenticator remains active until confirmation. Confirmation ends other sessions and replaces all old recovery codes. Save the new list before leaving the page.

If you switch tabs, Still hides setup details and recovery codes until it verifies the session again. When verification fails, restore connectivity and select **Retry** in the same tab. Signing out, switching accounts or rotating the session invalidates the previous display.

In **Sign-in**, requiring a second factor needs an enrolled administrator with a recovery code remaining. Enabling this policy ends password-only sessions. On the next sign-in, affected users must enroll and verify a factor before they can open workspace data. Password sign-in always stays available as the first step. Google, email and other live providers are outside this release.

### Requests and resets

- A company domain enables requests from addresses at that exact domain. A person can choose **Join a workspace** at sign-in. Verify their identity and address independently before approving a Viewer invitation in **People → Requests**. No access is granted by the email domain alone.
- **Forgot password?** records a request for an eligible account. The public response is the same for unknown addresses. Verify the person before issuing a one-hour reset link. An administrator can also use **People → Manage → Reset password**. Deliver the link privately.
- Switching tabs hides the private link. Return to the original tab to verify the same session. If the check fails, restore connectivity and choose **Retry**. After a session change, issue a new link through **People**.
- The link lives in a URL fragment and is removed from the address bar during startup. Reopen the original link if you reload an unfinished form. A successful password reset ends existing sessions and keeps two-step verification in effect.

## Project access

**Roles** displays the server’s permission matrix. Administrators configure the workspace and accessible projects. Members manage issues, sprints, documents and files. Viewers can read, watch and discuss work. A project lead has the permissions of their workspace role.

In **Projects**, open **Settings** for an accessible project. **Details** changes its name, color, lead and visibility. The project key stays fixed. A workspace-visible project is available to active members of the workspace. A private project requires an explicit grant, including for administrators. Check **Access** before changing visibility. Explicit grants survive the switch to private.

- Compare the ID next to each name in **Lead** or **Access** with **Account ID** under the person’s email in **People**. Expand **Account ID** to see the complete value.
- Assign a replacement lead before deactivating a lead. Keep an active administrator in the workspace and on every private project.
- Role changes end sessions and revoke pending links issued by or for the affected user. Deactivation also removes project grants. Reactivation requires regranting private access. The person’s historical contributions remain.
- **Activity log** filters by category and only includes project activity the administrator can currently access. Concurrent changes require reviewing the latest settings before submitting again.

## AI assistant and access tokens

Configure the assistant in **Workspace settings → AI assistant** and review everyone’s tokens in **Workspace settings → Access tokens**. People create their own tokens under **Account security → Access tokens (MCP)**. The [AI assistant and MCP guide](ai-and-mcp.md) covers provider environment variables, checking and enabling a model, limits and usage, approvals, personal tokens and MCP clients.

## GitHub

Connect a GitHub App and link repositories in **Workspace settings → GitHub**. Each project sets its own rules in **Project settings → GitHub**. The [GitHub guide](github.md) covers permissions, matching, rules, webhooks and errors.

## Local operations

**Operations** shows process counters since startup, including requests, database connection waits, Valkey failures and write-lock acquisition. The 95th percentile and slowest duration are measured over the latest 512 samples per category. Lock measurements include database round trips. The file cleanup summary covers visible projects. A persistently growing delay warrants checking RustFS access and worker logs. The metrics reset on restart.

When a tab navigates away, the browser can cancel a request before the server sends response headers. **Cancelled** counts those requests. They contribute to total requests and timing samples. A disconnect after the response starts keeps the recorded status. Server errors and timeouts still appear in the error counts.

`/healthz` checks the process. `/readyz` checks database and schema readiness. An unavailable cache falls back to PostgreSQL. While object storage is offline, file transfers can fail even when the application is ready. Use [the recovery runbook](restore.md) for tested restoration steps and limits. The local deployment has one server, including process-local sign-in throttling. Test limits and monitor load before changing that topology.
