# The image `make modelcheck` runs in: GNAT-LLVM, which compiles Ada to
# LLVM bitcode, and GenMC, which model-checks that bitcode under weak
# memory models. Both are built against the distribution's LLVM 21.
# Pinned revisions and the two source fixes are explained in
# spike/RESULTS_GNATLLVM.md.
#
# Build (about ten minutes): docker build -t gada-modelcheck tools/modelcheck
FROM ubuntu:25.10
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates git make cmake gcc-15 g++-15 gcc g++ gnat-15 gprbuild \
      llvm-21 llvm-21-dev clang-21 lld-21 libclang-21-dev \
      libzstd-dev zlib1g-dev libxml2-dev libffi-dev libedit-dev \
      libcurl4-openssl-dev binutils file python3 \
    && rm -rf /var/lib/apt/lists/*
# Ubuntu's gnat-15 ships only versioned driver names.
RUN for t in gnat gnatmake gnatbind gnatlink gnatls gnatchop gnatclean gnatkr gnatname gnatprep; do \
      [ -e /usr/bin/$t-15 ] && ln -sf /usr/bin/$t-15 /usr/local/bin/$t; done; true
ENV PATH=/usr/lib/llvm-21/bin:$PATH

# GNAT-LLVM: the compiler. Its Ada runtime library does not build from
# these revisions, and checked code may not call it anyway.
WORKDIR /opt
ARG GNAT_LLVM_REV=3674c2c9
ARG LLVM_BINDINGS_REV=1d30e6a8
ARG GCC_REV=ea66397d
RUN git clone https://github.com/AdaCore/gnat-llvm.git \
 && cd gnat-llvm && git checkout -q ${GNAT_LLVM_REV} \
 && git clone https://github.com/AdaCore/llvm-bindings.git \
 && git -C llvm-bindings checkout -q ${LLVM_BINDINGS_REV} \
 && git clone --filter=blob:none --sparse --no-checkout https://github.com/gcc-mirror/gcc.git llvm-interface/gcc \
 && (cd llvm-interface/gcc && git sparse-checkout set gcc/ada && git checkout -q ${GCC_REV}) \
 && ln -s gcc/gcc/ada llvm-interface/gnat_src
WORKDIR /opt/gnat-llvm
RUN sed -i 's/if RB_File_Pos = -1 then/if Long_Integer (RB_File_Pos) = -1 then/' llvm-interface/gnat_src/gnatlink.adb
RUN make -C llvm-interface build-opt
ENV PATH=/opt/gnat-llvm/llvm-interface/bin:$PATH

# GenMC 0.20.0.
ARG GENMC_REF=fab5bba7d9efaf76990227c2f59d62c11c7ea2a3
RUN git clone https://github.com/MPI-SWS/genmc.git /opt/genmc-src \
 && cd /opt/genmc-src && git checkout -q ${GENMC_REF} \
 && cmake -DCMAKE_BUILD_TYPE=Release -DCMAKE_PREFIX_PATH=/usr/lib/llvm-21 -B build -S . \
 && cmake --build build -j"$(nproc)" \
 && cmake --install build \
 && rm -rf build

# The Ada runtime's sources (system.ads and the rest), which the
# compiler needs to read. This target lays them out and then tries to
# compile them, which fails with these revisions; only the layout is
# wanted, so the failure is ignored and the result is checked instead.
RUN (make -C /opt/gnat-llvm/llvm-interface gnatlib-automated > /tmp/gnatlib.log 2>&1 || true) \
 && test -n "$(find /opt/gnat-llvm/llvm-interface -name system.ads -path '*adainclude*' | head -1)" \
 && rm -f /tmp/gnatlib.log
WORKDIR /work
