# LLVM version constraints

## GenMC

Source: GenMC README at upstream HEAD fab5bba (2026-10-31, release 0.20.0).

- Supported LLVM majors: **19, 20, 21, 22** (README: "19.0.0, 20.0.0, 21.0.0, 22.0.0").
- Needs a C++20 compiler (g++ >= 14 recommended), plus matching `clang` and `llvm-config` of the same major.
- GenMC reads LLVM IR with the LLVM it is linked against, so the bitcode/.ll handed to it must be
  readable by that LLVM: produced by the SAME major or an OLDER one (LLVM reads older bitcode,
  not newer). Textual .ll is less forgiving than .bc across majors - prefer .bc.
- Provisional choice (GNAT-LLVM side had not written yet when this was added): I will pick the
  newest GenMC supports that apt.llvm.org ships, see "Chosen" below once fixed.

## GNAT-LLVM

Source: GNAT-LLVM README at upstream master (read 2026-12-08).

- Supported LLVM: **21.1.x only** ("Install LLVM and Clang 21.1.x"). The build goes through
  AdaCore/llvm-bindings, which are generated for one LLVM major; other majors are not expected to build.
- Also needs: GNAT front-end sources from GCC master (gcc/ada, symlinked as llvm-interface/gnat_src),
  a recent bootstrap GNAT + gprbuild, clang of the same major, llvm-dev (llvm-config).
- Emission: `llvm-gcc -c -emit-llvm x.adb` -> .bc, `llvm-gcc -c -S -emit-llvm x.adb` -> .ll.
- **Common version with GenMC (19-22): LLVM 21.** GNAT-LLVM side will build against apt.llvm.org
  LLVM 21.1.x and hand over both .bc and .ll produced by LLVM 21. GenMC should be built against
  LLVM 21 (or 22, which can read 21 bitcode).

## Chosen (GenMC side, after reading the GNAT-LLVM section)

- **LLVM 21** is the common version. GenMC image `genmc-spike:llvm21` (apt.llvm.org 21.1.x on Debian trixie)
  is the primary one. GenMC 0.20.0 (fab5bba) also built cleanly against LLVM 19 (`genmc-spike:llvm19`)
  and LLVM 22 (`genmc-spike:llvm22`); the 22 image is a fallback reader for LLVM-21 bitcode.
