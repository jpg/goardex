# Goardex file format

Version 1. [SPEC.md](SPEC.md) says what an index does; this says where each byte goes.

Goardex 1.0 writes it, and every later version reads it. [Later versions](#later-versions) says what can still be added. Files from before 1.0 have version 0, and are read too. They differ in that number, and in [how their identity is made](#several-files).

## Conventions

- Integers are little-endian. `u8` to `u64` are unsigned, `i64` is two's complement, `f32` and `f64` are IEEE 754.
- A **varint** is an unsigned LEB128 number of at most 64 bits, in its shortest form. A longer form is an error.
- A **bitmap** is one set of 32-bit numbers in the [portable Roaring format](https://github.com/RoaringBitmap/RoaringFormatSpec). It is not aligned. Its values are document numbers below `N`.
- An **array of width w** holds unsigned integers of `w` bytes. Width 0 means that every value is 0, and takes no room.
- Names of fields and analysers are UTF-8. Keys, keywords and words are any bytes, and in the order of those bytes as unsigned numbers.
- **Aligned to n** means that the distance from the start of the file is a multiple of `n`. The bytes skipped are 0.
- `N` is the number of documents. Documents are 0 to `N - 1`.

If `data` does not start at a suitable address in memory, or the machine is big-endian, a reader copies the arrays and vectors. Everything else is read byte by byte.

## Limits

| What | At most |
| --- | --- |
| Documents | 2^32 - 1 |
| Fields | 65,535 |
| Field name, analyser name | 255 bytes, and at least 1 |
| Word, keyword or key | 65,535 bytes. It may be empty, except in a text field. |
| Different words in a field | 2^32 - 1 |
| Times a word occurs in a field of one document, and words in that field | 2^32 - 1 |
| Vector dimensions | 65,535, and at least 1 |
| File | 2^63 - 1 bytes |

A builder reports an error rather than pass a limit, except that it leaves out the words of a text that are too long. A reader checks every sum and product for overflow before it slices or allocates, and allocates nothing whose size it has not first compared with the bytes that are there.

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
| 0 | 8 bytes | `goardex` and a zero byte |
| 8 | u32 | Format version |
| 12 | u32 | Number of sections |
| 16 | u32 | `N` |
| 20 | u32 | CRC-32C of the header and section table, with these four bytes as 0 |
| 24 | u64 | Length of the file |
| 32 | 16 bytes | Identity |
| 48 | 16 bytes | 0 |

A reader refuses a version higher than those it knows.

### Section table

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u16 | Section type |
| 2 | u16 | Field number, or 65,535 for none |
| 4 | u32 | Bit 0: required. Other bits are 0. |
| 8 | u64 | Offset of the section in the file |
| 16 | u64 | Length, without the zeros that follow |
| 24 | u32 | CRC-32C of the section |
| 28 | u32 | 0 |

Rows are in order of type, then field, with no two alike. A reader skips a section whose type it does not know, unless it is required. Then it refuses the file and gives the type's number. Every type below is required, except Peaks and Parts, which never are.

### Section types

| Type | Name | For |
| --- | --- | --- |
| 0 | | Never used. A reader refuses it. |
| 1 | Fields | The file. Exactly one, in every file. |
| 2 | Words | Text, keyword, key |
| 3 | Matches | Text, keyword |
| 4 | Lengths | Text |
| 5 | Positions | Text that asks for phrases |
| 6 | Column | Key, keyword, numbers, time, bool, point |
| 7 | Vectors | Vector |
| 8 | Stored | Stored |
| 9 | | Not used, and passed over like any type that a reader does not know |
| 10 | Peaks | Text with a word in more than 64 documents |
| 11 | Parts | Text that asks for quick searches inside words |

A field has either all its sections in a file or none. Peaks and Parts can be missing: a search is then slower, with the same results.

### Several files

A builder may put some fields in a second file, such as large stored values that can load later. Both files hold the same Fields section and the same identity. A reader that is asked for a field with no sections says that its file is missing.

The identity says which build a file belongs to. It is the first 16 bytes of the SHA-256 of these:

| Type | Contents |
| --- | --- |
| u32 | `N` |
| rows | One for each section of the build, over all its files, in order of type, then field. The Fields section counts once. |

| Offset in a row | Type | Contents |
| --- | --- | --- |
| 0 | u16 | Section type |
| 2 | u16 | Field number, or 65,535 |
| 4 | u64 | Length of the section |
| 12 | 32 bytes | SHA-256 of the section |

Every section counts, also one of a type that a reader does not know. Two builds therefore share an identity only if they hold the same things. In a file of version 0 a row has the section's CRC-32C in place of its SHA-256, as a u32, and nothing says `N`.

## Fields

A u16 count, then each field in the order it was given to the builder, which is its number:

| Type | Contents |
| --- | --- |
| u8 | 1 key, 2 text, 3 keyword, 4 int64, 5 float64, 6 time, 7 bool, 8 vector, 9 point, 10 stored |
| u8 | Bit 0: keeps positions, for text only. Other bits are 0. |
| u8, bytes | Length of the name, then the name in UTF-8 |
| u8, bytes, u32 | Text only: length of the analyser's name, the name, and its version |
| u32 | Vector only: dimensions |

Names are unique. At most one field is a key. Then every document has a key, and no two have the same.

## Words

Every different word of one field, in order of its bytes, a shorter word before a longer one that begins with it. A word's place in that order, from 0, is its **number**. Words are in blocks of 16; the last block may have fewer.

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u32 | Number of words, `W` |
| 4 | u32 | Documents that have the field |
| 8 | u64 | Text: the sum of all lengths. Others: 0. |
| 16 | u32 | Length in bytes of the longest word |
| 20 | u32 | 0 |
| 24 | rows | One for each block, and one more for the end |

Each row has three u64: where the block starts in this section, where its first record starts in Matches, and where its first record starts in Positions. The last is 0 for a field without positions, and the second is 0 for a key. The final row holds the three ends. The blocks follow the rows.

Each word in a block is:

| Type | Contents |
| --- | --- |
| varint | Bytes it shares with the word before it. 0 for the first in a block, otherwise as many as there are. |
| varint, bytes | How many bytes follow, and those bytes |
| varint | `df`, the number of documents that have it. Never 0. Left out for a key, where it is 1. |
| varint | If `df` is 1: the document |
| varint | If `df` is 1, text only: how many times the word is in it. Never 0. |
| varint | If `df` is more than 1: the length of its record in Matches |
| varint | With positions: the length of its record in Positions |

Records are in the order of the words, with nothing between them, so a record starts where the row says plus the lengths before it in the block.

A search finds the block with a binary search over the first words, then reads at most 16.

## Matches

One record for each word in two or more documents.

- Keyword: a bitmap of its documents.
- Text: a u8 width `w`, then an array of width `w` with the word's count in each document, in order of document, less 1. Then a bitmap of its documents, which has the rest of the record.

`w` is 0, 1, 2 or 4, the smallest that holds the counts less 1. The bitmap has exactly `df` values. Counts are not aligned.

## Lengths

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u32 | The greatest length |
| 4 | u8 | Width `w`: 0, 1, 2 or 4, the smallest that holds it |
| 5 | 3 bytes | 0 |
| 8 | array | `N` lengths of width `w`: how many words the field has in each document. 0 if the document does not have the field. If the field has a word, `w` is not 0, and a reader checks this when it opens a file. |
| | bitmap | The documents that have the field. Left out if all do. |

The bitmap tells a document with no value from one whose text has no words. The average length is the sum of lengths divided by the documents that have the field, both in Words.

## Positions

One record for each word. It has, for each of the word's documents in order, as many varints as the word's count there: the first position, then the gap from each to the next. Gaps are at least 1. A position is below 2^32.

If the word is in more than 128 documents, the record starts with an array of u64: where in the record the 129th, the 257th and so on begin. It is not aligned.

The first word that the analyser finds in a text has position 0. The second value of a field starts 1,024 after the last position of the first, and so on. A value that has no words takes no positions. The analyser counts the words it leaves out, so a phrase knows that something was there. A phrase can have at most 1,000 other words among its own, and never crosses from one value to the next: a reader finds none with a word 1,024 or more after the one before it.

A reader that wants a document adds up the counts in Matches from the last array entry before it, and passes over as many varints. For documents close together it goes on from where it is.

## Peaks

The most that each common word can add to a score, for each block of 64 of its documents. A search uses it to pass over documents that cannot be among the best. It covers the words that are in more than 64 documents; `P` is how many there are, and `B` is the number of their blocks. A field without such words has no such section.

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u32 | `P` |
| 4 | u32 | 0 |
| 8 | rows | `P` rows of 16 bytes, in order of word |
| | u32 | `B` last documents, one for each block |
| | u16 | `B` peaks, one for each block |

A row has a u64, the word's first block; a u32, the word's number; a u16, the word's tenth best share; and a u16, 0. A word has `df / 64` blocks, rounded up, and only the last can have fewer than 64 documents.

A word's **share** in a document is `c / (c + 0.3 + 0.9 × length / average)`, where `c` is its count there: BM25 with K1 of 1.2 and B of 0.75, without the factors that are the same for every document. It is stored times 65,535, rounded down. Every step is an f64, rounded by itself and in this order, so that all machines get the same number:

```
average = total / documents          both from Words
base    = 1.2 × (1 - 0.75)           the f64 nearest to 0.3
slope   = 0.9 / average              0.9 is the f64 nearest to 1.2 × 0.75
share   = floor(c / ((c + base) + slope × length) × 65535)
```

 A block's peak is the largest share in it, plus 1, so that the exact number is always below it. A search with another K1 or B does not use this section.

The average is that of the file alone. If a reader searches several files as one index, their common average `a` differs from the file's own, `f`. Then:

- a block's peak times `max(1, a / f)` is still above every share in it, because the length in a share shrinks by `a / f` at most;
- the tenth best share times `min(1, a / f)` is still below the real one, but only if no document of the file is deleted. Otherwise it is not used, as the best may be among those.

Peaks stay correct when documents are deleted. They are then higher than they need to be, and the search passes over less.

## Parts

Where the parts of words are, so that a search for the words with "leph" in them need not read every word. For this, a byte 0 follows each word. For every three bytes that are then side by side in some word, the section lists the blocks of Words that have such a word. `R` is how many different threes there are.

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u32 | `R` |
| 4 | u32 | 0 |
| 8 | rows | `R` rows of a u64, in order of the three bytes |
| | lists | The list of each row, with nothing between them |

The highest 24 bits of a row are the three bytes, the first of them highest. The other 40 say where the row's list starts, from the end of the rows. A list ends where the next one starts, or the section does.

A list has a varint for each block, in order: how many blocks are passed over since the one before it, or since the beginning. So 0 is the next block.

A word that has a part of three bytes or more is in a block that is in the lists of all its threes. For a part of two bytes, it is in the list of some three that begins with those two, which the 0 makes true at the end of a word as well. The blocks can also have none, because the threes can be in different words. So a reader looks at each word of the blocks that it finds. For a part of one byte it reads every word.

A field that asks for Parts has the section even if it has no words. When files are joined, the new one has it if any of them does.

## Column

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u64 | Number of values, `V` |
| 8 | i64 | Base |
| 16 | u32 | Documents that have the field |
| 20 | u8 | Width of a value, `w` |
| 21 | u8 | Width of an offset, `o`: 0, 4 or 8 |
| 22 | 10 bytes | 0 |
| 32 | array | If `o` is not 0: `N + 1` offsets of width `o`. Then zeros, to align to 8. |
| | array | `V` values of width `w` |
| | bitmap | The documents that have the field. Left out if all do. |

`o` is 0 when no document has more than one value. Then `V` is `N` and document `d` has value `d`, which is 0 if the field is missing. Otherwise document `d` has the values from offset `d` up to offset `d + 1`. Offsets never decrease, the first is 0 and the last is `V`. `o` is 4 if `V` is below 2^32.

| Field | Value |
| --- | --- |
| Key, keyword | The word's number. The base is 0. |
| Int64, time | The number less the base, as an unsigned number. The base is the smallest number that a document has, or 0 if none has one. A time is in milliseconds since 1970, in UTC, rounded down, also before 1970. |
| Bool | 0 or 1. The base is 0. |
| Float64 | An f64, so `w` is 8. The base is 0. NaN is refused when added, and -0 becomes 0. Infinity is a number like any other. |
| Point | Two i32, latitude and then longitude, in ten-millionths of a degree, so `w` is 8. The base is 0. Latitude is from -900,000,000 to 900,000,000, and longitude from -1,800,000,000 up to but not including 1,800,000,000. |

Except for floats and points, `w` is 0, 1, 2, 4 or 8, the smallest that holds every value. A document's values are in increasing order, without repeats, and points in order of latitude, then longitude. A key and a bool have one value at most. A degree given as a float is rounded to the nearest number that fits, and halves away from 0.

Because a key's words are in order, comparing two numbers compares two keys. That makes it cheap to break ties.

## Vectors

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u32 | Dimensions, as in Fields |
| 4 | u32 | Number of vectors, `V` |
| 8 | u32 | Form: 0 or 1 |
| 12 | 52 bytes | 0 |
| 64 | f32 or u16 | `V` vectors, in order of document |
| | f32 | Form 1 only, aligned to 4: `V` scales |
| | f32 | Aligned to 4: `V` lengths, the square root of each vector's sum of squares, worked out in f64 from the numbers a reader gets |
| | bitmap | The documents that have a vector. Left out if all do. |

In **form 0** each number is an f32, exactly as supplied.

In **form 1** each number is a u16, the upper half of an f32 whose lower half is 0. A reader multiplies it by the vector's scale, in f32. A scale is finite and above 0, and 1 for a vector of zeros. Numbers of this kind have 8 significant bits. Some models work in them and then scale each vector to length 1, which hides it: the results look like full f32 numbers.

A builder uses form 1 for a field if every vector has a scale that gives back each of its numbers to within one part in 2^21, about the rounding of a few f32 operations, and 0 as 0. Otherwise it uses form 0, unless the program asked for form 1. Then each number is rounded to the nearest that form 1 can hold, which moves it by at most one part in 256. The scale is 1, or 2^-23 if the vector has a number below 2^-126, since an f32 has fewer bits for those. (If the vector also has one above 2^104, the scale is 1 and the small one can become 0.) If a rounded vector would be longer than an f32 can say, each of its numbers is rounded towards 0 instead, by less than one part in 128. All of a field's vectors have the same form. A reader refuses a form it does not know.

A reader takes any scale. Goardex finds one for a vector like this, in f64 unless it says otherwise, and `near(x)` is the nearest f32 whose lower half is 0. Of two as near, it is the one whose last bit is 0, and it is never infinite:

1. If every number is 0, the scale is 1. Otherwise `top` is the largest number without its sign.
2. For `m` from 128 to 255, `s` is `top × 128 / m`. Each number `x` that is not 0 has the ratio `y / near(f32(y))`, where `y` is `x / s` without its sign.
3. If the largest ratio less the smallest is 2^-19 or more, it goes on with the next `m`.
4. Otherwise the scale is `f32(s × (smallest + largest) / 2)`, and the numbers are `near(f32(x / scale))`. If the scale is finite and above 0, and every number comes back as above, this is the one.

If there is none, form 1 does not fit. If the program asked for it, the scale is 1 and the numbers are `near(x)`. A field without vectors has form 0, unless the program asked for form 1.

The vectors start aligned to 64. The nth vector belongs to the nth document in the bitmap, so a missing vector takes no room. A builder refuses a vector whose length an f32 cannot hold, and one that is not all zeros but whose length rounds to 0.

## Stored

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | u32 | Documents that have the field |
| 4 | u8 | Width of an offset, `o`: 4 or 8 |
| 5 | 3 bytes | 0 |
| 8 | array | `N + 1` offsets of width `o`, into the bytes |
| | bytes | The values, one after another |
| | bitmap | The documents that have the field. Left out if all do. |

Offsets never decrease and the first is 0. The last is the number of bytes, and `o` is 4 if that is below 2^32. The bitmap tells an empty value from a missing one.

## Generation

Not a section but a file of its own, for an index that changes. [SPEC.md](SPEC.md#add-update-and-delete) says how it is used. A folder has one or more files as above, its **segments**, and beside them the generation, which lists them and says which of their documents are deleted.

| Offset | Type | Contents |
| --- | --- | --- |
| 0 | 8 bytes | `goarlive` |
| 8 | u32 | Format version, as in an index |
| 12 | u32 | Number of segments |
| 16 | u64 | Number of this generation. The first is 1. |
| 24 | u64 | Length of the file |
| 32 | u32 | CRC-32C of the file, with these four bytes as 0 |
| 36 | 28 bytes | 0 |
| 64 | rows | One for each segment, 40 bytes |
| | bitmaps | The deleted documents of each segment that has any, in the same order, with nothing between |

| Offset in a row | Type | Contents |
| --- | --- | --- |
| 0 | 16 bytes | The segment's identity |
| 16 | u64 | Length of its file |
| 24 | u32 | Its `N` |
| 28 | u32 | How many of its documents are deleted. Fewer than `N`, or 0: a segment without live documents is left out. |
| 32 | u64 | Length of its bitmap here. 0 if none are deleted. |

- A generation is called `<number>.live`, with 20 digits, and a segment `<identity>.goardex`, with 32 hexadecimal digits in lower case. The highest number is the one in force.
- `lock` belongs to whoever writes to the folder. A file that is being written has `.new` after its name. A writer may remove any file with the name of a generation or a segment, with or without `.new`, that is not in use. It leaves every other file alone, and a reader ignores them.
- The version is that of the generation file alone, and each segment has its own. A reader refuses a version higher than those it knows. The bytes that are 0 here are 0 in version 1, and a reader checks that.
- Each segment is a full build in one file. All have the same Fields section, byte for byte, with a key.
- A key is live in one segment at most. Document `d` of a segment has the number `d` plus the `N` of every segment before it. The sum of every `N` is at most 2^32 - 1.
- There is at least one segment, since it says what the fields are. An index without documents has one with `N` 0.

A segment does not say that it belongs to a folder, so each can also be opened alone. It then shows its deleted documents too.

## Checking

| When | What |
| --- | --- |
| `Open` | Header, its checksum, section table, Fields. The fixed part of every section, that its arrays fit, that offsets and block rows never decrease, and the bitmaps of documents that have a field. |
| A search reads a word | Its block, its counts and its bitmap: documents below `N`, as many as `df`, nothing left over. For a phrase, the positions that it reads. If it uses Peaks, that the word has as many blocks as it should, and that each block it reads ends with the document that Peaks says. If it uses Parts, that the blocks it reads there are in order and exist |
| A program opens a column, or a search first uses one | That every word's number is below `W`. For a column of strings, every block of words too |
| A folder is read | The generation's checksum, that its rows and bitmaps fill it, and that each segment has the identity, length, `N` and fields that it says. Then each segment as `Open` does. |
| `Verify` | All of the above for everything, every checksum, that padding is 0, that words are in order, that widths are the smallest, and that Words, Column, Lengths, Positions, Peaks and Parts agree with each other |

A damaged file gives an error, never a crash or a read outside `data`. Only `Verify` finds a changed value that still looks valid. A peak that is too low is one of those: a search would leave out a document that belongs among the best. So is a block that Parts leaves out: a search inside words would miss its words.

## The same input gives the same bytes

Nothing above leaves a choice to the writer, apart from how a set is laid out. A reader takes any layout that the Roaring format allows. Goardex writes each container of `n` values in `r` runs like this:

- as runs, if `2 + 4r` is less than `2n` and less than 8,192;
- otherwise as an array if `n` is at most 4,096, and as a bitset if it is more.

The output has no times, paths, machine names or library versions. If a later Goaring writes different bytes for the same set, that is a change to Goardex's output and its tests say so.

## Why it is like this

Measured on 22,376 real documents in five languages, with 178,943 different words, on an M1 Max:

| Question | Measured | Decision |
| --- | --- | --- |
| Vectors in 16 bits? | One provider's vectors, 512 numbers each, all fit form 1. They take half the room, and 18 MB in place of 31 MB once compressed with zstd. The 20 nearest were the same, in the same order, in 300 tests of 300. | Form 1 where it fits, form 0 elsewhere |
| Points as two f64, or two i32? | 16 bytes or 8. An i32 is right to 6 mm. | i32 |
| Positions: how often a place to jump to? | Every 128 documents: 0.1 MB in four fields, and 0.008 ms for a usual phrase. Every 16: 0.9 MB, and 0.002 ms. | 128 |
| Goaring for every list, or gaps between documents? | 13.7 MB against 7.6 MB, of a file near 70 MB with its vectors | Goaring. One kind of list keeps every set operation the same. |
| Words in one document | 82,339 of 178,943 | No bitmap; the document is beside the word |
| Counts of more than 256 | None | One byte is enough almost always; the width is chosen for each word |
| Search inside words: which list, for 670,209 words of source code in 27 MB? | Every word read: 37 ms for four letters. From threes to words: 0.4 ms and 13.0 MB. From threes to blocks of 16 words: 0.8 ms and 6.3 MB. | Blocks, for the fields that ask |
| Check every bitmap when opening? | 5.5 ms for 96,604 of them | No. It is affordable, but keeping them open takes memory and checking one when it is read takes 0.06 µs. |
| Size of the words themselves | 2.5 MB, in blocks of 16 | No compression beyond shared beginnings |

The gaps are the first thing to try if size matters more than expected: lists of 128 documents or fewer would save 1.9 MB.

## Later versions

- Every later version of Goardex reads version 1, and finds the same documents in it. The files in `testdata/1.0` are there to test that.
- A new kind of data gets a new section type. If a file can still be searched correctly without it, it is not required, and older readers skip it.
- Any other change raises the format version. `Open` then gives an older reader `ErrVersion`, and never a wrong answer: a new type of field, option or form of vectors, or a use for bytes and bits that are 0 here.
- A writer gives a file the lowest version that has all it needs. So an older Goardex reads what a newer one writes, unless the file has something that it cannot know.
- A text field can only be searched with the analyser that built it, by name and version. The analysers in this repository therefore keep their words as long as the file version is read: a better one for a language gets another name, and the old one stays.

Planned: an approximate index for vectors, and a form of vectors with one byte for each number.

Counts by value, extracts, prefixes of keywords and the search syntax needed nothing here.
