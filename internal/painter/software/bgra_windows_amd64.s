//go:build !purego

#include "textflag.h"

DATA swapMask<>+0(SB)/8, $0x0704050603000102
DATA swapMask<>+8(SB)/8, $0x0f0c0d0e0b08090a
GLOBL swapMask<>(SB), RODATA|NOPTR, $16

// func swapBlocksSSSE3(pixels []byte)
// Swap red and blue in sixteen pixels per iteration. No alignment required.
TEXT ·swapBlocksSSSE3(SB), NOSPLIT, $0-24
	MOVQ pixels_base+0(FP), AX
	MOVQ pixels_len+8(FP), CX
	MOVOU swapMask<>(SB), X4
	SHRQ $6, CX
	JZ done
loop:
	MOVOU (AX), X0
	MOVOU 16(AX), X1
	MOVOU 32(AX), X2
	MOVOU 48(AX), X3
	PSHUFB X4, X0
	PSHUFB X4, X1
	PSHUFB X4, X2
	PSHUFB X4, X3
	MOVOU X0, (AX)
	MOVOU X1, 16(AX)
	MOVOU X2, 32(AX)
	MOVOU X3, 48(AX)
	ADDQ $64, AX
	DECQ CX
	JNZ loop
done:
	RET
