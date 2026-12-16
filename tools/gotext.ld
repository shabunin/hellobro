/* Go's code goes first, in a section of its own, and all of C's stays
   together after it. ld's own order puts the jumps to glibc's memcpy and
   memchr (picked as it starts, by what the CPU has), and C's seldom run
   code, before Go's and the rest of C's after it. Once Go's is 16 MB,
   further than a Thumb call reaches, the calls between them go through
   stubs, and for those jumps ld (2.44) then writes the pickers' addresses
   without their Thumb bit: the program dies before main. */
SECTIONS
{
	.text_go : { *go.o(.text) }
}
INSERT BEFORE .init;
