# Dedicated browser input binary v2

The two dedicated input data channels use the DCEP protocol name
`omnipus.input.v2`. A page that still asks for `omnipus.input.v1` gets the
input state `failed` with the reason "The live browser was updated. Reload the
page to use it again." Any other protocol, and any packet with another version
byte, fails the connection. There is no input transport fallback.

A packet is `4f 42 49` (OBI), version byte `02`, a kind byte, a little-endian
uint32 presence bitmap (9 header bytes), then the present fields in bit order.
Golden packets for both sides: `contracts/testdata/browser-input-v2-packets.json`.

## Page to server

Kinds: 1 mouse_move, 2 mouse_down, 3 mouse_up, 4 wheel, 5 key_down, 6 key_up,
7 text.

| Bit | Field | Encoding |
| --- | --- | --- |
| 0 | x | float64 LE |
| 1 | y | float64 LE |
| 2 | capture_width | float64 LE |
| 3 | capture_height | float64 LE |
| 4 | button | UTF-8 |
| 5 | delta_x | float64 LE |
| 6 | delta_y | float64 LE |
| 7 | key | UTF-8 |
| 8 | code | UTF-8 |
| 9 | key_code | float64 LE |
| 10 | text | UTF-8 |
| 11 | modifiers | float64 LE |
| 12 | url | UTF-8 |
| 13, 14 | retired with v2 (picture number); a packet that sets one is refused | none |
| 15 | input_epoch | float64 LE |
| 16 | control_epoch | float64 LE |
| 17 | reliable_seq | float64 LE |
| 18 | hover_seq | float64 LE |
| 19 | gesture_barrier | float64 LE |

Each UTF-8 field starts with its uint16 little-endian byte length. Absence is
kept apart from zero or empty text. The generated schema decides ranges,
integer fields, enums and character limits.

Unknown bits or kinds, malformed UTF-8, nonfinite numbers, truncated values,
trailing bytes and packets over 65536 bytes fail the connection, and so do
damaged counters and gaps in the numbering. A pointer input without a position
or picture size is refused alone and still counts in the numbering.

## Server to page

Only on `input-reliable`. All fields are always present; numbers are float64 LE.

| Kind | Message | Bits | Length | Last field |
| --- | --- | --- | --- | --- |
| 8 | browser_input_finished | 15, 16, 20 (`0x00118000`) | 33 bytes | finished_through_seq |
| 9 | browser_input_dropped | 15, 16, 21, 22 (`0x00618000`) | 34 bytes | through_seq, then lost_unstarted as one byte `00` or `01` |

`control_epoch` names the round of commands whose numbering is meant. An input
may arrive before its command: it waits, and it is dropped after 3 s. When a
command discards older waiting inputs, they are reported in their own round.
Reports never cross to a replaced connection.
