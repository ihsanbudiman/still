# Transfer issues with CSV

These are offline file transfers. No Jira account or network connection to Jira is needed. Keep the file private. It can include descriptions and identifiers.

## Import into an accessible project

1. Sign in as an administrator. Open the project, choose **Project settings → Import and export**, and select **Jira CSV file**. Use comma-separated UTF-8 with one header row. Quote fields containing commas, quotes or newlines, doubling embedded quotes.
2. Match each source column to a Still field or **Do not import**. Check the example cells. Map every unrecognized status to an existing workflow column. The file must include an issue key and a summary.
3. Choose **Preview import** and review the counts, first five rows, warnings and errors. The first 100 diagnostics are shown. Resolve every error before applying. **Back to mapping** lets you fix a mapping. Replace the file if the source values need correction.
4. Choose **Import** with the confirmed count. A project change can invalidate a preview. Review it again before continuing. If confirmation was lost, use **Retry import** on that page. The retry uses the same receipt. If the connection drops, keep the transfer page open until the connection returns. A temporary project refresh warning leaves the pending file and retry available in that tab. If **Check your session** appears, choose **Retry** when you are back online. Still hides the preview while checking the account. When your original access is verified, choose **Retry import**. If you changed accounts, lost access or closed the page, verify the imported keys before starting another transfer.

This sample expects an empty project with key `EX` and workflow columns named `To do` and `Done`.

```csv
Issue id,Issue key,Issue Type,Summary,Parent,Status,Story Points,Original estimate
10,EX-40,Epic,Prepare pilot,,To do,,
20,EX-12,Story,"Check receipts, including returns",10,Done,0,1800
30,EX-15,Sub-task,Print test receipt,20,To do,,
```

The story’s estimate is 30 minutes and its point value is explicitly zero. The next issue number is at least 41. The server validates the whole file again under the project lock. If one row cannot be applied the batch rolls back. Conflicts with live or deleted keys must be resolved explicitly in the source file. Still never overwrites or silently changes a key.

| Fields | How to prepare them |
|---|---|
| Issue key, Summary | Use the target project key, a hyphen and a number from 1 through 2,147,483,647. Provide a nonempty summary up to 255 characters. |
| Issue id, Parent id, Parent key, Epic Link | Use unique in-file IDs or issue keys. Epics are roots. A story, task or bug can belong to an epic. A subtask needs a parent story, task or bug. Parents can appear after children. |
| Status, Priority, Issue Type | Use supported choices. A blank type defaults to Task. A blank status uses the first column outside Done. Preview warns about this default and rejects a blank status if every column is Done. |
| Assignee, Reporter | Use a unique accessible name, email or Still user ID. Reconcile account IDs when crossing systems. |
| Labels, Fix Version/s | Labels may use repeated columns or semicolon-separated names. Use one release per issue. |
| Start date, Due date | Use calendar dates in `YYYY-MM-DD` form. |
| Story Points, Original estimate | Use whole points. Estimates use seconds divisible by 60. Map minute values to **Estimate minutes** instead. Leave unknown values empty. |
| Sprint, Sprint State | Use a consistent name. A new sprint without state is planned. Only one sprint can be active. Subtasks inherit the parent’s sprint. |
| Sprint Start, Sprint End, Sprint Timezone | Supply dates for active or completed sprints. Only issues in a Done column may enter a completed sprint. Historical completed imports have **No burndown history**. The transfer cannot reconstruct past scope changes or modify a tracked completed sprint. |

## Export a project, selection or filtered view

Administrators and members can export. Use **Export CSV** in **All issues** to choose selected rows, the current filters across pages or the entire accessible project. **Current filters** applies the filter rules across all pages. Matching epics are included even when grouping hides them in the list. Parents added just for context are omitted. The project settings page exports the whole project. Check the preview before **Download CSV**. When a parent is outside the selection, the CSV retains its key. Include or import that parent first if the destination needs it.

Still writes parent rows before their children and protects formula-like spreadsheet cells with an apostrophe. Preserve original Still headers for re-import. Rich descriptions become plain text. Comments, attachments, worklogs, automation rules and detailed change history stay in the source system.

Each transfer supports up to 5,000 issue rows and 5 MiB of CSV. Import accepts up to 128 columns, 128 mapped statuses, 128 sprints, 100 labels per issue and 96 KiB per cell. Split larger batches by hierarchy or export smaller filtered selections.
