# voice-service and whisper-server in one image; the pod runs a container of
# each. Every model is inside, so nothing is downloaded when a pod starts.
# A release, built for any processor with AVX2 (the published image follows
# main). It dies with "Illegal instruction" without AVX2, which includes this
# image run on an Apple Mac with an old QEMU.
FROM --platform=$BUILDPLATFORM debian:bookworm-slim AS whisper
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates cmake git make crossbuild-essential-amd64 && rm -rf /var/lib/apt/lists/*
RUN git init -q /src && cd /src \
    && git fetch -q --depth 1 https://github.com/ggml-org/whisper.cpp 96ec4d9823e9d0211944172da35f9f29134af990 && git checkout -q FETCH_HEAD \
    && cmake -B build -DCMAKE_BUILD_TYPE=Release -DCMAKE_SYSTEM_NAME=Linux -DCMAKE_SYSTEM_PROCESSOR=x86_64 \
      -DCMAKE_C_COMPILER=x86_64-linux-gnu-gcc -DCMAKE_CXX_COMPILER=x86_64-linux-gnu-g++ \
      -DCMAKE_EXE_LINKER_FLAGS="-static-libgcc -static-libstdc++" -DBUILD_SHARED_LIBS=OFF \
      -DGGML_NATIVE=OFF -DGGML_AVX=ON -DGGML_AVX2=ON -DGGML_FMA=ON -DGGML_F16C=ON -DGGML_BMI2=ON \
      -DGGML_AVX512=OFF -DGGML_OPENMP=OFF -DWHISPER_BUILD_TESTS=OFF \
    && cmake --build build -j4 --target whisper-server

FROM --platform=linux/amd64 python:3.12-slim
RUN uname -m | grep -qx x86_64

ADD --chmod=644 --checksum=sha256:c6138d6d58ecc8322097e0f987c32f1be8bb0a18532a3f88f734d1bbf9c41e5d \
    https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.en.bin /models/ggml-small.en.bin
# Less accurate and about three times quicker, for a server that needs it.
ADD --chmod=644 --checksum=sha256:a03779c86df3323075f5e796cb2ce5029f00ec8869eee3fdfb897afe36c6d002 \
    https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-base.en.bin /models/ggml-base.en.bin

COPY --from=whisper /src/build/bin/whisper-server /usr/local/bin/whisper-server
# Fails the build if a library is missing.
RUN whisper-server --help > /dev/null 2>&1

WORKDIR /srv
COPY requirements.txt constraints.txt ./
# torch without the GPU libraries; what it needs comes with the second install.
RUN --mount=type=cache,target=/root/.cache/pip \
    pip install --no-deps -c constraints.txt --index-url https://download.pytorch.org/whl/cpu torch \
    && pip install -c constraints.txt -r requirements.txt

# The files pocket-tts asks for, at the versions it asks for them.
ENV HF_HOME=/models/hf
RUN python - <<'PY'
from huggingface_hub import hf_hub_download as get
repo, d = "kyutai/pocket-tts-without-voice-cloning", "languages/english/"
rev = "a7056f505a4a8ca72d8b5fb1440071d6f1a35739"
for f in ("model.safetensors", "embeddings/anna.safetensors", "embeddings/charles.safetensors"):
    get(repo, d + f, revision=rev)
get(repo, d + "tokenizer.json", revision="00eac05ed3d16bdc3f6b5d598874019c34a89214")
PY
ENV HF_HUB_OFFLINE=1 ORT_DISABLE_TELEMETRY=1 PYTHONUNBUFFERED=1 VOICE_HOST=0.0.0.0

COPY app/ ./app/
# ADD --chmod gave /models the files' mode, so nobody but root could open it.
# Debian already has a group called voice.
RUN chmod 755 /models && chmod -R a+rX /models/hf && useradd -r -u 10001 receptionist
USER 10001
EXPOSE 8775
CMD ["python", "-m", "app.main"]
