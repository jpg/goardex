# Goarbell file format

Version 1. [SPEC.md](SPEC.md) says what an index does; this says where each byte goes. The outline is that of a [Goardex file](../FORMAT.md).

Goardex 1.0 writes it, and every later version reads it. A later version can add a section of another type. If the file can be matched correctly without it, the section is not required, and older readers skip it. Any other change raises the version, and a writer gives a file the lowest version that has all it needs. Files from before 1.0 have version 0. They differ only in that number, and are read too.

## Conventions

- Integers are little-endian. `u8` to `u64` are unsigned.
- A **varint** is an unsigned LEB128 number of at most 64 bits, in its shortest form. A longer form is an error.
- A **string** is a varint with its length in bytes, then the bytes.
- A **bitmap** is one set of 32-bit numbers in the [portable Roaring format](https://github.com/RoaringBitmap/RoaringFormatSpec), laid out as in a [Goardex file](../FORMAT.md#the-same-input-gives-the-same-bytes). It is not aligned. Its values are numbers of wishes.
- Names of fields and analysers are UTF-8. Keys and values are any bytes, and in the order of those bytes as unsigned numbers.
- **Aligned to n** means that the distance from the start of the file is a multiple of `n`. The bytes skipped are 0.

## Limits

| What | At most |
| --- | --- |
| Wishes, and numbers that removed ones had | 2^32 - 1 |
| Fields | 65,535 |
| Field name, analyser name | 255 bytes, and at least 1 |
| Word, keyword or key | 65,535 bytes |
| Conditions in a wish | 1,000 |

A reader allocates nothing whose size it has not first compared with the bytes that are there.

## File

| Part | Place |
| --- | --- |
| Header | The first 64 bytes |
| Section table | Straight after, 32 bytes for each section |
| Sections | In the table's order, each aligned to 64 |

The last section ends the file.

### Header

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | 8 bytes | `goarbell` |
| 8 | u32 | Format version |
| 12 | u32 | Number of sections: 3, or more if a later version adds some |
| 16 | u32 | `End`, the number after the last wish's. The next new wish gets it. |
| 20 | u32 | CRC-32C of the header and section table, with these four bytes as 0 |
| 24 | u64 | Length of the file |
| 32 | 32 bytes | 0 |

### Section table

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u16 | Section type. Never 0. |
| 2 | u16 | Field number, or 65,535 for none |
| 4 | u32 | Bit 0: required. Other bits are 0. |
| 8 | u64 | Offset of the section in the file |
| 16 | u64 | Length, without the zeros that follow |
| 24 | u32 | CRC-32C of the section |
| 28 | u32 | 0 |

Rows are in order of type, then field, with no two alike. Fields (1), Wishes (2) and Layers (3) are in every file, once each, for no field and required. A reader skips a section of another type, unless it is required. Then it refuses the file and gives the type's number.

## Fields

A varint with the number of fields, and then for each:

| Part | Contents |
| --- | --- |
| string | Name |
| u8 | Type, as in Goardex: 2 text, 3 keyword, 4 int64, 5 float64, 6 time, 7 bool, 9 point |
| string, varint | Only for text: name and version of the analyser |

Fields have their numbers from 0, in this order. No two have the same name.

## Wishes

A bitmap of the wishes there are, below `End`. Then the key of each as a string, in the order of their numbers. No two are the same.

## Layers

Each wish is a list of **conditions** that must all hold. A wish without conditions wants everything. A condition has **parts**, of which one must hold. If it has no parts, nothing will do. The **shape** of a condition is the field and the question of each part. A layer has one condition of each of its wishes, all of one shape. If a wish has several of that shape, the first is in layer 0 of the shape, the next in layer 1, and so on. So a shape's layers are numbered from 0 without gaps, and every wish in one of them is in the one before it.

A varint with the number of layers, and then for each:

| Part | Contents |
| --- | --- |
| varint | Which layer of its shape this is |
| varint | Number of parts, and for each a varint with the field and a `u8` with the question |
| bitmap | The wishes that have a condition here. At least one. |
| | What each part needs, in the same order |

The questions are these. Adding 128 turns one around.

| Question | Asks for | Fields | What the part needs |
| --- | --- | --- | --- |
| 0 | One of some values, or words | text, keyword, bool | A varint with the number of values. For each, in ascending order, a string with the value and a bitmap of the wishes that name it. |
| 1 | A number in a range | int64, float64, time | For each wish of the layer, in order, two `u64`: the least and the greatest number that will do |
| 2 | Any value | All | Nothing |
| 3 | A phrase | text | For each wish of the layer, in order: a varint with how many more words can be among its own, a varint with the number of its words, which is at least 2, and for each a varint and a string. The varint is how far the word is from the one before it. For the first it is 0. |
| 4 | A place in a box | point | For each wish of the layer, in order, two places: the southwest corner and the northeast corner |
| 5 | A place in a circle | point | For each wish of the layer, in order, a place and an `f64`: the centre, and how many metres a place can be from it |

- The value of a bool is `true` or `false`.
- Both ends of a range will do themselves. They sort as what they stand for. An int64, or a time in milliseconds since 1970, has its sign bit flipped. A float64 is taken as its bits: all of them flipped if it is negative, and otherwise the sign bit. No item has NaN, and -0 is 0. An end can be next to a number rather than one itself: "above 5" has the number after that of 5, and an open end is 0 or 2^64 - 1. So an end need not stand for a number. If the least is above the greatest, nothing will do.
- In a phrase, how many more words there can be is at most 1,000, and with the greatest distance between two of its words comes to at most 1,023. The values of a field are 1,024 apart, as in a [Goardex file](../FORMAT.md#positions), so no phrase goes from one to the next.
- A place is two `i32`, as in a [Goardex file](../FORMAT.md#column): latitude and then longitude, in ten-millionths of a degree. The south of a box is not above its north. If its west is greater than its east, it goes across the 180th meridian. The metres are finite and not negative.
- Beside a condition with a phrase, a wish has one for each of the phrase's words, with that word in the phrase's place. Matching is quicker for them, and gives the same without.
- Parts are in order of field, then question, and one before the same turned around.
- Layers without ranges, phrases and areas come before those with them. Then they are in order of their shape, and of their number. Shapes are in the order of their bytes: for each part the field as two bytes, the higher first, and then the question as it is stored.

## The same input gives the same bytes

A builder that gets the same fields and the same changes in the same order writes the same file, on any machine.
