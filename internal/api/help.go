package api

import (
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

type helpArticle struct {
	ID, Title string
	Steps     []string
	Code      string
	URL, Link string
}

type setupCheck struct {
	ID, Title, Status, Detail, URL string
}

type helpPage struct {
	Articles []helpArticle
	Checks   []setupCheck
}

const recipientExample = "participant_ref,email,first_name,last_name,position\nexample-1,alex@example.invalid,Alex,Example,Engineering\n"

func (s *Server) help(w http.ResponseWriter, r *http.Request) {
	data := helpPage{Articles: helpArticles()}
	if s.signedIn(r) {
		groups, err := s.campaigns.Groups()
		if err != nil {
			failure(w, err)
			return
		}
		templates, err := s.campaigns.Templates()
		if err != nil {
			failure(w, err)
			return
		}
		profiles, err := s.campaigns.Profiles()
		if err != nil {
			failure(w, err)
			return
		}
		hasRecipients, hasEmail, hasLanding, hasSMTP := false, false, false, false
		for _, g := range groups {
			hasRecipients = hasRecipients || g.PeopleCount > 0
		}
		for _, t := range templates {
			hasEmail = hasEmail || t.Kind == "email"
			hasLanding = hasLanding || t.Kind == "landing"
		}
		for _, p := range profiles {
			hasSMTP = hasSMTP || p.Mode == "smtp"
		}
		status := func(yes bool) string {
			if yes {
				return "Available"
			}
			return "Needs setup"
		}
		origin, _ := url.Parse(s.campaigns.PublicURL)
		ip, _ := netip.ParseAddr(origin.Hostname())
		public := origin.Scheme == "https" && origin.Hostname() != "localhost" && !strings.HasSuffix(origin.Hostname(), ".localhost") && !(ip.IsValid() && (ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified()))
		originStatus, originDetail := "Local preview only", "Recipients on other computers need a reachable HTTPS campaign URL."
		if public {
			originStatus, originDetail = "Configured · test reachability", "Open a launched test campaign link from another network. Lure does not probe your server."
		}
		smtpStatus := "Needs setup for email"
		if hasSMTP {
			smtpStatus = "Configured · test delivery"
		}
		data.Checks = []setupCheck{
			{"login", "Administrator login", "Ready", "You are signed in. Your login remains active across normal navigation.", "/dashboard"},
			{"public-url", "Campaign URL", originStatus, s.campaigns.PublicURL + " — " + originDetail, "/help#public-url"},
			{"smtp", "SMTP delivery", smtpStatus, "Local preview works without SMTP. A saved profile does not prove delivery: send a test email and check the inbox.", "/sending-profiles"},
			{"recipients", "Recipient group", status(hasRecipients), "Use a small authorized test group first. Replace the example CSV addresses with your own.", "/groups"},
			{"email", "Email template", status(hasEmail), "Review the subject, message and personalized campaign link.", "/email-templates"},
			{"landing", "Landing page", status(hasLanding), "Preview the page and its feedback before launching.", "/landing-pages"},
		}
	}
	s.render(w, r, "help.html", page{Title: "Help", Active: "help", Wide: true, Help: data}, 200)
}

func (s *Server) helpCSV(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="lure-recipients-example.csv"`)
	_, _ = w.Write([]byte(recipientExample))
}

func helpArticles() []helpArticle {
	return []helpArticle{
		{"first-campaign", "Create your first test campaign", []string{
			"1. Open Recipients and add a group containing only your own authorized test address. Download the example CSV below and replace its example address.",
			"2. Open Email templates and Landing pages. Use the supplied examples or create your own, then preview them.",
			"3. Open Campaigns → Create campaign. Select Email phishing, your group, both templates and the Local preview sending profile. Leave the start empty and choose a future end time in UTC.",
			"4. Save and review the draft. Check the frozen recipients and content, confirm permission and choose Start local preview. This keeps the message in the app without sending email.",
			"5. Open Local mailbox, select the campaign and open a recipient message. Follow its campaign link, interact with the simulated page and submit. Use invented information; the form records fixed events without reading its contents.",
			"6. Return to the campaign results. Visits, information entry and submissions have separate columns; results refresh every 15 seconds while visible. Finish the test campaign when done.",
			"7. For a real email test, configure and test SMTP and your public HTTPS URL first. Create a new campaign using that SMTP profile and an address you control; verify receipt, the link and the results before adding more recipients.",
		}, "", "/campaigns/new", "Create campaign"},
		{"installation", "Install, start and log in", []string{
			"From a source checkout, run make build. The executable is bin/lure. Keep your private data inside a dedicated project directory and use the same --data-dir every time. Initialization creates the administrator credential; it does not overwrite an existing credential.",
			"Open http://127.0.0.1:3491 and log in as admin using the contents of admin.token in that data directory. Treat that file as a password. The administrator interface listens only on loopback. For a remote server, use an SSH tunnel for administration.",
			"The separate participant listener uses port 3492 by default. Keep the process running while campaigns are active. Log out explicitly on a shared computer.",
		}, "make build\n./bin/lure --data-dir ./data init\n./bin/lure --data-dir ./data serve", "/login", "Log in"},
		{"public-url", "Make campaign links reachable: URL, DNS and HTTPS", []string{
			"Use a hostname you control, point its DNS to your server and configure a reverse proxy with a valid HTTPS certificate. Proxy only the participant listener on 127.0.0.1:3492. Preserve the original Host header, including a custom public port if used. Keep administration on 127.0.0.1:3491.",
			"Start Lure with --public-url set to the HTTPS origin, without a path or query. The example below is a placeholder; replace awareness.example.com with your actual hostname. The reverse proxy must run on the same host for this loopback example.",
			"After launching a small test, open a recipient's complete campaign link from another network. A 404 at the public root is expected: only active tokenized campaign paths exist. A configured HTTPS address is not proof that DNS, TLS or forwarding works.",
			"Drafts freeze the public origin. If you change it, edit or recreate drafts before launch. Existing paused campaigns require their original origin to resume. Restarting the server pauses active and scheduled campaigns; review them before resuming.",
		}, "./bin/lure --data-dir ./data serve \\\n  --listen 127.0.0.1:3491 \\\n  --participant-listen 127.0.0.1:3492 \\\n  --public-url https://awareness.example.com", "", ""},
		{"smtp", "Configure SMTP and send a test email", []string{
			"Open Sending profiles → Add SMTP profile. Select SMTP server. Enter a recognizable profile name, the permitted sender name/address, SMTP host and port, and any username/password required by your mail provider.",
			"Use the connection security and port specified by your provider: STARTTLS required or implicit TLS. Certificate verification stays enabled. Plain SMTP is available only for a local loopback test server. Set a per-campaign rate from 1 to 120 emails per minute.",
			"Save the profile, reopen it and use Send test email with an address you control. Check the inbox and spam folder. Server acceptance means the gateway accepted the message, not that the recipient received it. Saving configuration alone does not test it.",
			"Select this sending profile when creating an email campaign. Leaving a saved password blank keeps it. Changing a library profile does not alter existing campaigns: edit a draft or pause an active campaign and explicitly select the updated profile.",
			"If delivery fails, check the host/port, TLS mode, credentials, sender permission, provider limits and your server's outbound connection rules. Ask your mail administrator about the provider's sender verification requirements. Do not disable TLS verification to hide configuration errors.",
		}, "", "/sending-profiles", "Open sending profiles"},
		{"recipients", "Import recipients from CSV", []string{
			"Open Recipients → Add recipient group. Upload UTF-8 CSV or paste it, then save. A selected file replaces the pasted text. The limit is 10,000 recipients and 2 MiB per group.",
			"The email column is required. Optional columns are participant_ref, first_name, last_name and position. Without participant_ref, the normalized email is used as the stable reference. Gophish-style First Name, Last Name, Email and Position headings also work.",
			"Duplicate emails or references, unknown columns and invalid addresses are rejected. Use one row per person and quote fields containing commas. The example uses an intentionally undeliverable address: replace it before a real email test.",
			"A campaign copies the group when its draft is saved. Later group edits do not change that saved roster. Edit and review the draft to use the updated group.",
		}, recipientExample, "/help/recipients.csv", "Download example CSV"},
		{"templates", "Create email templates and landing pages", []string{
			"In Email templates, create or edit the name, subject, message and button label. You can also provide an HTML body. Personalize with the exact tokens shown below. Use {{.URL}} for the recipient's unique campaign link; preview the stored result.",
			"Email HTML is sanitized: scripts, forms and unsafe attributes are removed. External images are not loaded in the local preview. Use the message preview inside a campaign to check real personalization for its frozen recipient.",
			"In Landing pages, set the heading, explanation, button and feedback. Enable the simulated sign-in form when you want to distinguish a visit from an information-entry attempt. The form never reads or sends typed values, passwords or sessions.",
			"Campaign drafts keep copies of their content. Library changes do not silently update a saved or launched campaign; edit the draft and review it again before launch.",
		}, "Hello {{.FirstName}} {{.LastName}},\nPlease review your document: {{.URL}}\n\nOther available tokens: {{.Email}} and {{.Position}}", "/email-templates", "Open email templates"},
		{"launch", "Review, launch and schedule", []string{
			"Create a campaign with a name, delivery channel, recipient group, email template, landing page and sending profile. A future start is optional; the end time is required and must be within one year. All campaign times are UTC.",
			"Save the draft, check its roster and content, then confirm that you have permission for these recipients. Approving a future start schedules it; otherwise it starts immediately. A draft alone never sends email.",
			"Email delivery uses the selected profile. Local preview only fills the local mailbox. Assigned QR campaigns use each recipient's QR download and do not send email. Each person's campaign link is private to that person.",
		}, "", "/campaigns", "Open campaigns"},
		{"results", "Understand results and delivery states", []string{
			"The dashboard shows current campaign totals; each campaign shows per-recipient results. Visible pages update every 15 seconds. Only the first occurrence of each event is counted for a recipient.",
			"Opened is an email-image load; viewed is a landing-page visit. Mail scanners and proxies can cause both, so neither proves a person interacted. Entered means an input/paste event occurred; submitted means the form was submitted. Reported means the participant used Report this message.",
			"Pending is waiting, sending is in progress, sent is SMTP acceptance and previewed is local mailbox delivery. Failed means transfer did not begin. Uncertain means acceptance is unknown: check the gateway before explicitly retrying, because a retry could send a duplicate.",
			"No field contents, passwords, sessions, IP addresses or user agents are retained by the participant workflow. Without JavaScript, submitting the form records a submission but cannot establish an entry event.",
		}, "", "/dashboard", "Open dashboard"},
		{"controls", "Pause, finish, retry and duplicate", []string{
			"Pause stops subsequent delivery and disables participant links; an already-running send completes before pause returns. Resume requires explicit confirmation. Finish, cancel and expiry also disable links. None of these actions recalls emails already sent.",
			"A server restart pauses running and scheduled campaigns and marks any in-flight send uncertain. Review and explicitly resume. Failed and uncertain retries are separate actions; inspect provider delivery records before retrying uncertain mail.",
			"Duplicate creates a new unapproved draft using current library selections, fresh dates and no old delivery authority. Draft, finished and cancelled campaigns can be explicitly deleted with their results. Stop an active campaign first.",
		}, "", "/campaigns", "Manage campaigns"},
		{"qr", "Assigned QR campaigns and standalone QR codes", []string{
			"For campaign tracking, create an Assigned QR campaign with a recipient group and landing page. Launch it, then download each person's QR image from their results row. Distribute each code only to its intended recipient.",
			"QR codes in the separate QR library point directly to the URL you enter. Their destinations are saved locally, and PNG/SVG downloads are available. They do not create a campaign or track visits. Lure never fetches the destination while generating an image.",
		}, "", "/qr", "Open QR library"},
		{"migration", "Move campaign history to Cloud", []string{
			"Open Campaigns, expand Move campaign history to Lure Cloud and confirm that you may transfer this participant data. Download the private JSON file. In Cloud, open Go migration, upload the file, review its counts and confirm the import.",
			"The snapshot includes campaign names, recorded states, participant references/names and fixed interaction timestamps. Sent mail and local previews remain distinct. SMTP credentials, active links, template contents, delivery failures/uncertainty, draft schedules and standalone QR destinations stay in Go. New Cloud campaigns require fresh scope, recipients, approval and payment.",
			"Import one final snapshot per installation. Reimporting the same file is idempotent; Cloud rejects a changed snapshot with the same source identity. Limits are 500 campaigns, 5,000 participants, 10,000 enrollments, 20,000 events, 25,000 combined records and 5 MiB. Over-limit snapshots are rejected whole, never silently truncated.",
			"The offline command below reads a stopped database without changing it. Run the updated server once to create its stable migration identity, or supply your own stable --source-id UUID for an older database. Keep that identity with the installation. Protect and delete downloaded copies when no longer needed. Existing printed links continue to use Go.",
		}, "./bin/lure --data-dir ./data migrate-cloud --output ./lure-cloud-migration.json", "/campaigns", "Download from Campaigns"},

		{"backup", "Back up, restore and update", []string{
			"Stop Lure before copying the private data directory. Keep library.db, admin.token and smtp.key together in a protected backup. The database holds recipients, templates, campaigns, results and sessions; smtp.key is needed to decrypt saved SMTP passwords.",
			"To restore, keep a copy of the current directory, restore all three files together with private permissions and start the compatible Lure binary with that --data-dir. A missing SMTP key cannot be regenerated to recover existing passwords.",
			"Before updating the executable, stop it and make that backup. Review the update's release notes, replace/build the binary, then restart against the same data directory. Verify login, campaign links and results. Running and scheduled campaigns require explicit review/resume after restart.",
			"An older backup can reintroduce records deleted since that backup. Review restored recipients and results before use. Protect backups as carefully as the running database.",
		}, "", "", ""},
		{"troubleshooting", "Troubleshooting: nothing sends or links do not work", []string{
			"No email: check that the campaign is launched, its start has arrived, it has not expired or paused, and its profile is SMTP rather than Local preview. Check the delivery state and test the saved profile. Allow time for the configured sending rate.",
			"Campaign link gives 404: use the full recipient link, verify the run is active and within its dates, and confirm the correct public hostname. The public root, administrator routes and paused/finished links intentionally return 404. A host mismatch can return 403; preserve the original Host through the proxy.",
			"CSV fails: check the header names, UTF-8 encoding, valid addresses, duplicate rows and the size limit. Download the example and try a single authorized recipient first.",
			"Login fails: use admin and the admin.token from the same --data-dir as the running server. Keep your credential private. If you see an old screen after an update, refresh the page and confirm the intended binary/port.",
			"An action is stale: refresh the campaign and review its latest state before retrying. Another tab or a completed action may have changed it. Opening Help never sends mail, starts campaigns or changes your settings.",
		}, "", "/help#first-campaign", "Return to the first-campaign guide"},
	}
}
