//! Zacatrus patch (sistemas/orbit-parches in the Orquestador's repo): «Report spam» and «Not
//! spam» teach the filter in front of Orbit.
//!
//! In front of our Orbit there is a filter (Postfix + rspamd, Orbit in relay mode) whose verdict
//! files a message in Spam (`crate::zaca_relay_spam`). Upstream's spam buttons only change the
//! folder of a thread, so rspamd never hears what the people judged. With this patch a thread
//! moved into Spam hands each message it received (not the ones sent from Orbit) to rspamd's
//! controller, `POST /learnspam` with the raw message, and a thread moved out of Spam to the
//! inbox or the archive does the same with `POST /learnham`.
//!
//! The controller comes from `ZACA_RSPAMD_CONTROLLER_URL` (`http://rspamd:11334`) and its
//! password, sent in the `Password` field, from `ZACA_RSPAMD_PASSWORD`; without the URL nothing
//! is sent and the buttons do what upstream's do. The lessons run in the background once the
//! move is stored: a slow, failing or absent controller never holds or fails the move, it only
//! leaves a log line. A message rspamd already learned is not an error.

use std::sync::{Arc, OnceLock};
use std::time::Duration;

use orbit_platform::Id;

use super::domains::parse_id;
use super::{MailError, MailFolder, MailRepository, ThreadChange};

/// rspamd's controller.
pub(super) struct Controller {
    url: String,
    password: Option<String>,
    client: reqwest::Client,
}

impl Controller {
    /// The controller named by `ZACA_RSPAMD_CONTROLLER_URL`, one for the process; `None` without
    /// it.
    pub(super) fn from_env() -> Option<Arc<Self>> {
        static FROM_ENV: OnceLock<Option<Arc<Controller>>> = OnceLock::new();
        FROM_ENV
            .get_or_init(|| {
                Self::new(
                    std::env::var("ZACA_RSPAMD_CONTROLLER_URL").ok(),
                    std::env::var("ZACA_RSPAMD_PASSWORD").ok(),
                )
            })
            .clone()
    }

    fn new(url: Option<String>, password: Option<String>) -> Option<Arc<Self>> {
        let url = url?.trim().trim_end_matches('/').to_owned();
        if url.is_empty() {
            return None;
        }
        let client = reqwest::Client::builder()
            .user_agent(concat!("orbit/", env!("CARGO_PKG_VERSION")))
            .connect_timeout(Duration::from_secs(5))
            .timeout(Duration::from_secs(60))
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .ok()?;
        Some(Arc::new(Self {
            url,
            password: password.filter(|password| !password.is_empty()),
            client,
        }))
    }

    async fn teach(&self, lesson: Lesson, raw: Vec<u8>) {
        let mut request = self
            .client
            .post(format!("{}/{}", self.url, lesson.path()))
            .body(raw);
        if let Some(password) = &self.password {
            request = request.header("Password", password);
        }
        match request.send().await {
            Ok(response) => {
                let status = response.status();
                let text = response.text().await.unwrap_or_default();
                // rspamd answers 208 (and says so) for a message it already learned.
                if status.is_success() || text.contains("already learned") {
                    tracing::info!(path = lesson.path(), %status, "zaca: rspamd learned a message");
                } else {
                    tracing::warn!(path = lesson.path(), %status, answer = %text, "zaca: rspamd did not learn a message");
                }
            }
            Err(error) => {
                tracing::warn!(path = lesson.path(), error = %error, "zaca: rspamd did not answer");
            }
        }
    }
}

/// What a move teaches rspamd.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Lesson {
    Spam,
    Ham,
}

impl Lesson {
    const fn path(self) -> &'static str {
        match self {
            Self::Spam => "learnspam",
            Self::Ham => "learnham",
        }
    }
}

/// The lesson of moving thread `thread_id`, now in `folder`, as `change` says: into Spam is
/// spam; out of Spam to the inbox or the archive is ham; anything else (to Trash, a restore)
/// teaches nothing.
pub(super) fn lesson(
    thread_id: &str,
    folder: &str,
    change: &ThreadChange,
) -> Option<(String, Lesson)> {
    let lesson = match change.folder? {
        MailFolder::Spam if folder != "spam" => Lesson::Spam,
        MailFolder::Inbox | MailFolder::Archive if folder == "spam" => Lesson::Ham,
        _ => return None,
    };
    Some((thread_id.to_owned(), lesson))
}

impl MailRepository {
    /// Hands the received messages of the moved threads to rspamd, in the background; nothing
    /// without a controller.
    pub(super) fn zaca_teach_rspamd(&self, lessons: Vec<(String, Lesson)>) {
        let Some(controller) = self.zaca_rspamd.clone() else {
            return;
        };
        if lessons.is_empty() {
            return;
        }
        let mail = Self::new(self.database.clone(), self.uploads.clone(), self.app_key);
        tokio::spawn(async move {
            for (thread_id, lesson) in lessons {
                let receipts = match received(&mail, &thread_id).await {
                    Ok(receipts) => receipts,
                    Err(error) => {
                        tracing::warn!(error = %error, %thread_id, "zaca: the messages to teach rspamd");
                        continue;
                    }
                };
                for receipt_id in receipts {
                    match mail.read_raw(receipt_id).await {
                        Ok(raw) => controller.teach(lesson, raw).await,
                        Err(error) => {
                            tracing::warn!(error = %error, %receipt_id, "zaca: a message to teach rspamd");
                        }
                    }
                }
            }
        });
    }
}

/// The receipts of the messages thread `thread_id` received, oldest first.
async fn received(mail: &MailRepository, thread_id: &str) -> Result<Vec<Id>, MailError> {
    let receipts: Vec<String> = sqlx::query_scalar(
        "SELECT m.receipt_id FROM mail_thread_messages tm \
         JOIN mail_messages m ON m.id = tm.message_id \
         WHERE tm.thread_id = $1 AND tm.outgoing = 0 ORDER BY tm.created_at, m.id",
    )
    .bind(thread_id)
    .fetch_all(mail.database.pool())
    .await?;
    receipts.iter().map(|id| parse_id(id)).collect()
}

#[cfg(test)]
mod tests {
    use std::net::{IpAddr, Ipv4Addr};
    use std::sync::Arc;

    use orbit_mail::{AuthOutcome, DmarcVerdict, Verdict};
    use orbit_platform::{
        AttachmentMutationCoordinator, Id, LocalBlobStore, TestDatabase, TimestampMillis,
        UploadLimits, UploadService,
    };

    use super::{Controller, Lesson, MailFolder, MailRepository, ThreadChange, lesson};
    use crate::mail_intake::{InboundMessage, MailIntake, Recipient, Source};
    use crate::repositories::identity::{IdentityRepository, SetupRequest};

    fn to(folder: MailFolder) -> ThreadChange {
        ThreadChange {
            folder: Some(folder),
            ..ThreadChange::default()
        }
    }

    #[test]
    fn only_moves_into_and_out_of_spam_teach() {
        let of = |folder, change| lesson("t", folder, &change).map(|(_, lesson)| lesson);
        assert_eq!(of("inbox", to(MailFolder::Spam)), Some(Lesson::Spam));
        assert_eq!(of("archive", to(MailFolder::Spam)), Some(Lesson::Spam));
        assert_eq!(of("spam", to(MailFolder::Inbox)), Some(Lesson::Ham));
        assert_eq!(of("spam", to(MailFolder::Archive)), Some(Lesson::Ham));
        assert_eq!(of("spam", to(MailFolder::Spam)), None);
        assert_eq!(of("spam", to(MailFolder::Trash)), None);
        assert_eq!(of("inbox", to(MailFolder::Archive)), None);
        assert_eq!(of("trash", ThreadChange::default()), None);
    }

    #[test]
    fn no_controller_without_a_url() {
        assert!(Controller::new(None, Some("secret".to_owned())).is_none());
        assert!(Controller::new(Some(" ".to_owned()), None).is_none());
        let controller = Controller::new(Some("http://rspamd:11334/".to_owned()), None).unwrap();
        assert_eq!(controller.url, "http://rspamd:11334");
        assert!(controller.password.is_none());
    }

    /// A message from Ann to `box@one.test`, with the extra `headers`.
    fn mail(message_id: &str, headers: &str) -> Vec<u8> {
        format!(
            "From: Ann <ann@sender.test>\r\nTo: Box <box@one.test>\r\nSubject: Invoice for October\r\n\
             Message-ID: <{message_id}>\r\nDate: Thu, 22 Oct 2026 10:00:00 +0000\r\n{headers}\r\nHello.\r\n"
        )
        .into_bytes()
    }

    /// Moving a thread into Spam posts each message it received to `/learnspam` with the
    /// password, and out of Spam to `/learnham`; a message sent from Orbit is not taught, other
    /// moves teach nothing, a repository without a controller moves as upstream's, and a
    /// controller that is down never stops the move.
    #[tokio::test]
    async fn moves_into_and_out_of_spam_teach_rspamd() {
        use axum::body::Bytes;
        use axum::extract::Path;
        use axum::http::HeaderMap;

        let database = TestDatabase::new().await.unwrap();
        let now = TimestampMillis::now();
        let identity = IdentityRepository::new((*database).clone());
        identity
            .store_setup_token(
                "operator-secret",
                TimestampMillis::from_millis(now.as_millis() + 60_000),
            )
            .await
            .unwrap();
        let setup = identity
            .complete_setup(
                SetupRequest {
                    token: "operator-secret".to_owned(),
                    email: "owner@example.com".to_owned(),
                    display_name: "Owner".to_owned(),
                    password_hash: "unused".to_owned(),
                    workspace_name: "Orbit".to_owned(),
                    project_name: "General".to_owned(),
                },
                now,
            )
            .await
            .unwrap();
        let (workspace, owner) = (setup.workspace_id, setup.user_id);
        let membership: String = sqlx::query_scalar(
            "SELECT id FROM memberships WHERE workspace_id = $1 AND user_id = $2",
        )
        .bind(workspace.to_string())
        .bind(owner.to_string())
        .fetch_one(database.pool())
        .await
        .unwrap();
        let (domain, mailbox, address) = (Id::new_v7(), Id::new_v7(), Id::new_v7());
        let at = now.as_millis();
        sqlx::query(
            "INSERT INTO mail_domains (id, workspace_id, name, status, verify_token, created_at, updated_at) \
             VALUES ($1, $2, 'one.test', 'verified', 'token', $3, $3)",
        )
        .bind(domain.to_string())
        .bind(workspace.to_string())
        .bind(at)
        .execute(database.pool())
        .await
        .unwrap();
        sqlx::query(
            "INSERT INTO mailboxes (id, workspace_id, kind, name, owner_membership_id, status, created_at, updated_at) \
             VALUES ($1, $2, 'shared', 'Box', NULL, 'active', $3, $3)",
        )
        .bind(mailbox.to_string())
        .bind(workspace.to_string())
        .bind(at)
        .execute(database.pool())
        .await
        .unwrap();
        sqlx::query(
            "INSERT INTO mail_addresses (id, domain_id, mailbox_id, local_part, kind, created_at) \
             VALUES ($1, $2, $3, 'box', 'primary', $4)",
        )
        .bind(address.to_string())
        .bind(domain.to_string())
        .bind(mailbox.to_string())
        .bind(at)
        .execute(database.pool())
        .await
        .unwrap();
        sqlx::query(
            "INSERT INTO mailbox_members (mailbox_id, membership_id, created_at) VALUES ($1, $2, $3)",
        )
        .bind(mailbox.to_string())
        .bind(membership)
        .bind(at)
        .execute(database.pool())
        .await
        .unwrap();

        let (lessons, mut heard) = tokio::sync::mpsc::unbounded_channel();
        let rspamd = axum::Router::new().route(
            "/{lesson}",
            axum::routing::post(
                move |Path(lesson): Path<String>, headers: HeaderMap, body: Bytes| {
                    let lessons = lessons.clone();
                    async move {
                        let password = headers
                            .get("password")
                            .and_then(|value| value.to_str().ok())
                            .map(str::to_owned);
                        lessons.send((lesson, password, body.to_vec())).unwrap();
                        "{\"success\":true}"
                    }
                },
            ),
        );
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let rspamd_at = listener.local_addr().unwrap();
        tokio::spawn(async move { axum::serve(listener, rspamd).await.unwrap() });
        let down = std::net::TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap();

        let root = tempfile::tempdir().unwrap();
        let uploads = UploadService::new(
            (*database).clone(),
            Arc::new(LocalBlobStore::new(root.path().join("attachments"))),
            AttachmentMutationCoordinator::default(),
            UploadLimits::default(),
        );
        let repository = |url: Option<String>| {
            let mut mail = MailRepository::new((*database).clone(), uploads.clone(), [5; 32]);
            mail.zaca_rspamd =
                url.and_then(|url| Controller::new(Some(url), Some("secret".to_owned())));
            mail
        };
        let upstream = Arc::new(repository(None));
        let teaching = repository(Some(format!("http://{rspamd_at}/")));
        let unanswered = repository(Some(format!("http://{down}")));

        let intake = MailIntake::new(Arc::clone(&upstream), 52_428_800);
        let deliver = async |raw: Vec<u8>| -> Id {
            let receipts = intake
                .accept(InboundMessage {
                    source: Source::Smtp,
                    trace_len: 0,
                    raw,
                    mail_from: Some("ann@sender.test".to_owned()),
                    recipients: vec![Recipient::Mailbox {
                        workspace_id: workspace,
                        address_id: address,
                        rcpt: "box@one.test".to_owned(),
                    }],
                    peer_ip: IpAddr::V4(Ipv4Addr::new(192, 0, 2, 1)),
                    helo: "mx.sender.test".to_owned(),
                    tls: None,
                    auth: AuthOutcome {
                        spf: Verdict::Pass,
                        dkim: Verdict::Pass,
                        dmarc: DmarcVerdict::Pass,
                        aligned_domain: Some("sender.test".to_owned()),
                        temp_error: false,
                        spf_domain: Some("sender.test".to_owned()),
                        dkim_domain: Some("sender.test".to_owned()),
                        from_domain: Some("sender.test".to_owned()),
                    },
                })
                .await
                .unwrap();
            upstream.ingest(receipts[0], now).await.unwrap();
            receipts[0]
        };
        let first = mail("first@sender.test", "");
        deliver(first.clone()).await;
        let sent = deliver(mail(
            "sent@sender.test",
            "In-Reply-To: <first@sender.test>\r\n",
        ))
        .await;
        sqlx::query(
            "UPDATE mail_thread_messages SET outgoing = 1 \
             WHERE message_id = (SELECT id FROM mail_messages WHERE receipt_id = $1)",
        )
        .bind(sent.to_string())
        .execute(database.pool())
        .await
        .unwrap();
        let threads: Vec<String> =
            sqlx::query_scalar("SELECT id FROM mail_threads WHERE mailbox_id = $1")
                .bind(mailbox.to_string())
                .fetch_all(database.pool())
                .await
                .unwrap();
        assert_eq!(threads.len(), 1, "both messages are in one thread");
        let thread: Id = threads[0].parse().unwrap();
        let folder = async || -> String {
            sqlx::query_scalar("SELECT folder FROM mail_threads WHERE id = $1")
                .bind(thread.to_string())
                .fetch_one(database.pool())
                .await
                .unwrap()
        };
        let move_to = async |mail: &MailRepository, folder: MailFolder| {
            let change = ThreadChange {
                folder: Some(folder),
                ..ThreadChange::default()
            };
            mail.update_thread(workspace, owner, thread, &change)
                .await
                .unwrap();
        };
        let mut lesson = async || {
            tokio::time::timeout(std::time::Duration::from_secs(30), heard.recv())
                .await
                .expect("rspamd hears the lesson")
                .unwrap()
        };
        let taught = |path: &str| (path.to_owned(), Some("secret".to_owned()), first.clone());

        move_to(&upstream, MailFolder::Spam).await;
        move_to(&upstream, MailFolder::Inbox).await;

        move_to(&teaching, MailFolder::Spam).await;
        assert_eq!(folder().await, "spam");
        assert_eq!(lesson().await, taught("learnspam"));
        move_to(&teaching, MailFolder::Inbox).await;
        assert_eq!(folder().await, "inbox");
        assert_eq!(
            lesson().await,
            taught("learnham"),
            "the message sent from Orbit is not taught"
        );

        move_to(&teaching, MailFolder::Archive).await;
        move_to(&unanswered, MailFolder::Spam).await;
        assert_eq!(folder().await, "spam");
        move_to(&teaching, MailFolder::Trash).await;
        move_to(&teaching, MailFolder::Spam).await;
        assert_eq!(
            lesson().await,
            taught("learnspam"),
            "only moves into and out of Spam teach"
        );
        assert!(heard.try_recv().is_err());
    }
}
