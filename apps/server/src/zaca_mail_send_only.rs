//! Zacatrus patch (sistemas/orbit-parches in the Orquestador's repo): send-only mail domains.
//!
//! Upstream sends from a domain only while its MX points to Orbit (`send_readiness`,
//! `inbound_not_live`). A send-only domain keeps its mail at another provider (zacatrus.es stays
//! in Gmail, which forwards a copy to Orbit) and still sends from Orbit through its route, signed
//! with its DKIM key. The list is the table `zaca_mail_send_only` (one lowercase domain name per
//! row). Orbit only reads it and never creates it: without the table, or on any error, no domain
//! is send-only and upstream behaviour holds. Removing the patch leaves an unused table behind.
//!
//! Mail to a send-only domain never stays here (`is_local_domain`): its mailboxes live at the
//! other provider, so its recipients go out by the route like any outside domain's, even when its
//! MX check is OK or the address has a mailbox in Orbit. Delivered here, mail to a colleague
//! without an Orbit mailbox bounced with `5.1.1 No such user here`.

use orbit_platform::Database;

/// Whether `name` is a send-only domain.
pub async fn is_send_only(database: &Database, name: &str) -> bool {
    sqlx::query_scalar::<_, i64>("SELECT COUNT(*) FROM zaca_mail_send_only WHERE name = $1")
        .bind(name.to_ascii_lowercase())
        .fetch_one(database.pool())
        .await
        .is_ok_and(|count| count > 0)
}

/// Whether mail to `name`, a domain of this instance, may be delivered here: not when it is
/// send-only.
pub async fn takes_mail_here(database: &Database, name: &str) -> bool {
    if is_send_only(database, name).await {
        tracing::debug!(
            domain = name,
            "zaca send-only domain: its recipients go by the route"
        );
        return false;
    }
    true
}
