//! Zacatrus patch (sistemas/orbit-parches in the Orquestador's repo): the spam verdict of the filter
//! in front of Orbit.
//!
//! Upstream files a received message as spam only when DMARC failed. In front of our Orbit there
//! is a filter (Postfix + rspamd, Orbit in relay mode) that also judges reputation, block lists
//! and content, and writes its verdict the way rspamd's milter does: an `X-Spam: Yes` field.
//! A message carrying that field is filed like a DMARC failure: in Spam, and it does not join a
//! thread of the inbox.
//!
//! The field is trusted from anyone, on purpose: a sender who forges it only sends its own message
//! to Spam. Our relay removes the copies a message brings with it (Postfix `header_checks`), so
//! what Orbit sees is rspamd's verdict and not an upstream filter's.

/// The field rspamd's milter adds to a message it judges spam.
const FIELD: &[u8] = b"x-spam";

/// Whether the header of `raw` has an `X-Spam` field whose value starts with `yes`.
#[must_use]
pub fn flagged(raw: &[u8]) -> bool {
    for line in raw.split(|&byte| byte == b'\n') {
        let line = line.strip_suffix(b"\r").unwrap_or(line);
        if line.is_empty() {
            return false;
        }
        let Some(colon) = line.iter().position(|&byte| byte == b':') else {
            continue;
        };
        let (name, value) = line.split_at(colon);
        if name.trim_ascii_end().eq_ignore_ascii_case(FIELD)
            && value[1..]
                .trim_ascii_start()
                .get(..3)
                .is_some_and(|start| start.eq_ignore_ascii_case(b"yes"))
        {
            tracing::info!("zaca: the relay marked the message as spam (X-Spam: Yes)");
            return true;
        }
    }
    false
}

#[cfg(test)]
mod tests {
    use super::flagged;

    #[test]
    fn reads_the_header_only() {
        assert!(flagged(b"Subject: Hi\r\nX-Spam: Yes\r\n\r\nBody\r\n"));
        assert!(flagged(b"x-spam:yes\n\nBody\n"));
        assert!(!flagged(b"X-Spam: No\r\n\r\nBody\r\n"));
        assert!(!flagged(b"X-Spam-Status: Yes, score=9\r\n\r\nBody\r\n"));
        assert!(!flagged(b"Subject: Hi\r\n\r\nX-Spam: Yes\r\n"));
        assert!(!flagged(b"Subject: X-Spam: Yes\r\n\r\n"));
    }
}
