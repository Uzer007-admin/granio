//go:build !purego && !race

#include "textflag.h"

DATA alphaMask<>+0(SB)/8, $0x00ff000000000000
DATA alphaMask<>+8(SB)/8, $0x00ff000000000000
GLOBL alphaMask<>(SB), RODATA|NOPTR, $16
DATA correction<>+0(SB)/8, $0x0202020202020202
DATA correction<>+8(SB)/8, $0x0202020202020202
GLOBL correction<>(SB), RODATA|NOPTR, $16

// For the byte product p = channel * alpha, image/draw returns
// floor(p * 257 / (255 * 256)). The high half of p * 514 supplies
// the correction before shifting by 8. TestPremultiplyNRGBA checks
// every byte pair, including values where rounding to nearest differs.
// Multiplying 255 by alpha preserves the alpha lane itself.
TEXT ·premultiplySSE2(SB), NOSPLIT, $0-48
	MOVQ dst_base+0(FP), DI
	MOVQ src_base+24(FP), SI
	MOVQ dst_len+8(FP), CX
	SHRQ $4, CX
	JZ done
	PXOR X7, X7
	MOVOU alphaMask<>(SB), X6
	MOVOU correction<>(SB), X5
loop:
	MOVOU (SI), X0
	MOVOU X0, X1
	PUNPCKLBW X7, X0
	PUNPCKHBW X7, X1
	PSHUFLW $0xff, X0, X2
	PSHUFLW $0xff, X1, X3
	PSHUFHW $0xff, X2, X2
	PSHUFHW $0xff, X3, X3
	POR X6, X0
	POR X6, X1
	PMULLW X2, X0
	PMULLW X3, X1
	MOVOU X0, X2
	MOVOU X1, X3
	PMULHUW X5, X2
	PMULHUW X5, X3
	PADDW X2, X0
	PADDW X3, X1
	PSRLW $8, X0
	PSRLW $8, X1
	PACKUSWB X1, X0
	MOVOU X0, (DI)
	ADDQ $16, SI
	ADDQ $16, DI
	DECQ CX
	JNZ loop
done:
	RET

// In each 128-bit lane, replicate the two unpacked alpha words across RGBA.
DATA alphaShuffle<>+0(SB)/8, $0x8006800680068006
DATA alphaShuffle<>+8(SB)/8, $0x800e800e800e800e
GLOBL alphaShuffle<>(SB), RODATA|NOPTR, $16

// Same fixed-point correction as premultiplySSE2. Lane-local unpack and
// pack restore the original pixel order without a cross-lane shuffle.
TEXT ·premultiplyAVX2(SB), NOSPLIT, $0-48
	MOVQ dst_base+0(FP), DI
	MOVQ src_base+24(FP), SI
	MOVQ dst_len+8(FP), CX
	SHRQ $5, CX
	JZ doneAVX
	VPXOR Y7, Y7, Y7
	VBROADCASTI128 alphaMask<>(SB), Y6
	VBROADCASTI128 correction<>(SB), Y5
	VBROADCASTI128 alphaShuffle<>(SB), Y4
loopAVX:
	VMOVDQU (SI), Y0
	VPUNPCKHBW Y7, Y0, Y1
	VPUNPCKLBW Y7, Y0, Y0
	VPSHUFB Y4, Y0, Y2
	VPSHUFB Y4, Y1, Y3
	VPOR Y6, Y0, Y0
	VPOR Y6, Y1, Y1
	VPMULLW Y2, Y0, Y0
	VPMULLW Y3, Y1, Y1
	VPMULHUW Y5, Y0, Y2
	VPMULHUW Y5, Y1, Y3
	VPADDW Y2, Y0, Y0
	VPADDW Y3, Y1, Y1
	VPSRLW $8, Y0, Y0
	VPSRLW $8, Y1, Y1
	VPACKUSWB Y1, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $32, SI
	ADDQ $32, DI
	DECQ CX
	JNZ loopAVX
doneAVX:
	VZEROUPPER
	RET
