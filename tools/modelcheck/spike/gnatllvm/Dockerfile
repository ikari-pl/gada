# GNAT-LLVM built against distro LLVM 21.1.x (Ubuntu 25.10), bootstrap GNAT 15.
# Build:  docker build -t gnat-llvm-spike:21 .
FROM ubuntu:25.10
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates git make gcc-15 g++-15 gcc g++ gnat-15 gprbuild \
      llvm-21 llvm-21-dev clang-21 lld-21 libclang-21-dev libzstd-dev zlib1g-dev libxml2-dev \
      binutils file python3 \
    && rm -rf /var/lib/apt/lists/*
# Unversioned GNAT driver names (Ubuntu's gnat-15 only ships *-15) and LLVM tools on PATH.
RUN for t in gnat gnatmake gnatbind gnatlink gnatls gnatchop gnatclean gnatkr gnatname gnatprep; do \
      [ -e /usr/bin/$t-15 ] && ln -sf /usr/bin/$t-15 /usr/local/bin/$t; done; true
ENV PATH=/usr/lib/llvm-21/bin:$PATH
WORKDIR /opt
# GNAT-LLVM master tracks AdaCore's internal GNAT and can be ahead of gcc.gnu.org master.
# On 2026-12-08 master (9fa750ab) needed Einfo flag Record_Size_Depends_On_Discriminant that
# GCC master did not have yet, so pin the last commit before that change.
ARG GNAT_LLVM_REV=3674c2c9
RUN git clone https://github.com/AdaCore/gnat-llvm.git \
 && cd gnat-llvm && git checkout -q ${GNAT_LLVM_REV} \
 && git clone --depth 1 https://github.com/AdaCore/llvm-bindings.git \
 && git clone --depth 1 --filter=blob:none --sparse https://github.com/gcc-mirror/gcc.git llvm-interface/gcc \
 && (cd llvm-interface/gcc && git sparse-checkout set gcc/ada) \
 && ln -s gcc/gcc/ada llvm-interface/gnat_src \
 && (echo "gnat-llvm $(git rev-parse HEAD)"; \
     echo "llvm-bindings $(git -C llvm-bindings rev-parse HEAD)"; \
     echo "gcc $(git -C llvm-interface/gcc rev-parse HEAD)"; \
     llvm-config --version; gnatls -v | head -2) > /opt/VERSIONS
WORKDIR /opt/gnat-llvm
# GCC-master gnatlink.adb compares a System.CRTL.long with "=" that is not directly visible when
# the tool is compiled against the GNAT 15 bootstrap runtime; convert to Long_Integer instead.
RUN sed -i 's/if RB_File_Pos = -1 then/if Long_Integer (RB_File_Pos) = -1 then/' llvm-interface/gnat_src/gnatlink.adb
# 1. the compiler proper (llvm-gnat1, llvm-gcc, llvm-gnatmake, llvm-gnatbind ...)
RUN make -C llvm-interface build-opt
ENV PATH=/opt/gnat-llvm/llvm-interface/bin:$PATH
# 2. one static native runtime (libgnat.a / libgnarl.a + adainclude); kept in a separate
#    layer so a runtime failure does not lose the compiler.
RUN make -C llvm-interface gnatlib-automated || echo "RUNTIME BUILD FAILED" > /opt/RUNTIME_FAILED
WORKDIR /work
