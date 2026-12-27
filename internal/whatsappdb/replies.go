package whatsappdb

import (
	"context"
	"database/sql"
	"encoding/binary"
)

// Some older Desktop stores do not have a metadata column. Limit transfer
// before SQLite allocates a large result for an untrusted attachment.
func hasReplyMetadata(ctx context.Context, db *sql.DB) (bool, error) {
	var present bool
	err := db.QueryRowContext(ctx, `select exists(select 1 from pragma_table_info('ZWAMEDIAITEM') where name='ZMETADATA')`).Scan(&present)
	return present, err
}

// Desktop stores the quoted message's stanza ID in top-level protobuf
// field 5 of ZWAMEDIAITEM.ZMETADATA. Skip the embedded copy of the original
// (field 19), including its text and possible nested quotes. Unknown or
// malformed wire data must not turn a normal message into a reply.
func quotedStanzaID(blob []byte) string {
	var id string
	for len(blob) > 0 {
		key, n := binary.Uvarint(blob)
		if n <= 0 || key>>3 == 0 || key>>3 >= (1<<29) {
			return ""
		}
		blob = blob[n:]
		field, wire := key>>3, key&7
		if field == 5 && wire != 2 {
			return ""
		}
		switch wire {
		case 0:
			_, n = binary.Uvarint(blob)
			if n <= 0 {
				return ""
			}
			blob = blob[n:]
		case 1, 5:
			width := 8
			if wire == 5 {
				width = 4
			}
			if len(blob) < width {
				return ""
			}
			blob = blob[width:]
		case 2:
			length, n := binary.Uvarint(blob)
			if n <= 0 {
				return ""
			}
			blob = blob[n:]
			if length > uint64(len(blob)) {
				return ""
			}
			value := blob[:length]
			blob = blob[length:]
			if field == 5 {
				if len(value) == 0 || len(value) > 256 || id != "" {
					return ""
				}
				for _, b := range value {
					if b < 0x21 || b > 0x7e {
						return ""
					}
				}
				id = string(value)
			}
		default:
			return ""
		}
	}
	return id
}
