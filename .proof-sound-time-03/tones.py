"""Build and decode-check the 440/880 Hz Opus tones used in the packet proof."""
import ctypes as c
import json
import math
from base64 import b64encode
from pathlib import Path
import sys

# Opus 48 kHz stereo: 960 samples per channel are exactly 20 ms.
RATE, CHANNELS, FRAME, CYCLE = 48000, 2, 960, 40
AUDIO = 2049  # OPUS_APPLICATION_AUDIO from opus_defines.h.
lib = c.CDLL("libopus.so.0")


def api(name, result, *args):
    fn = getattr(lib, name)
    fn.restype, fn.argtypes = result, args
    return fn


P, I = c.c_void_p, c.c_int32
encoder = api("opus_encoder_create", P, I, c.c_int, c.c_int, c.POINTER(c.c_int))
decoder = api("opus_decoder_create", P, I, c.c_int, c.POINTER(c.c_int))
encode = api("opus_encode_float", I, P, c.POINTER(c.c_float), c.c_int, P, I)
decode = api("opus_decode_float", c.c_int, P, P, I, c.POINTER(c.c_float), c.c_int, c.c_int)
end_encode = api("opus_encoder_destroy", None, P)
end_decode = api("opus_decoder_destroy", None, P)


def level(samples, hz):
    step = math.tau * hz / RATE
    a = sum(x * math.cos(step * i) for i, x in enumerate(samples))
    b = sum(x * math.sin(step * i) for i, x in enumerate(samples))
    return 2 * math.hypot(a, b) / len(samples)


def tone(hz, other):
    err = c.c_int()
    enc = encoder(RATE, CHANNELS, AUDIO, c.byref(err))
    if not enc or err.value != 0:
        raise ValueError(f"encoder creation: {err.value}")
    pcm = (c.c_float * (FRAME * CHANNELS))()
    out = c.create_string_buffer(1275)
    frames = []
    try:
        for n in range(10 + CYCLE):
            for i in range(FRAME):
                value = 0.26 * math.sin(math.tau * hz * (n * FRAME + i) / RATE)
                pcm[2 * i] = pcm[2 * i + 1] = value
            size = encode(enc, pcm, FRAME, out, len(out))
            if size < 1:
                raise ValueError(f"encoding frame {n}: {size}")
            if n >= 10:
                frames.append(out.raw[:size])
    finally:
        end_encode(enc)
    dec = decoder(RATE, CHANNELS, c.byref(err))
    if not dec or err.value != 0:
        raise ValueError(f"decoder creation: {err.value}")
    levels = []
    try:
        for i, payload in enumerate(frames * 2):
            size = decode(dec, c.create_string_buffer(payload), len(payload), pcm, FRAME, 0)
            if size != FRAME:
                raise ValueError(f"{hz} Hz packet {i}: expected 960 decoded samples, got {size}")
            samples = pcm[::2]
            main, rival = level(samples, hz), level(samples, other)
            # The first decoded packet includes decoder startup; it still
            # must exceed the browser detector's 0.02 threshold by 2.5x.
            if main < (0.05 if i == 0 else 0.12) or main < 5 * rival:
                raise ValueError(f"{hz} Hz packet {i}: decoded levels {main:.5f} vs {rival:.5f}")
            levels.append((main, rival))
    finally:
        end_decode(dec)
    print(f"TONE hz={hz} packets={len(frames)} decoded={len(levels)} samples=960 "
          f"target_min={min(a for a, _ in levels):.5f} rival_max={max(b for _, b in levels):.5f}")
    return [b64encode(x).decode("ascii") for x in frames]


with Path(sys.argv[1]).open("x") as output:
    json.dump({440: tone(440, 880), 880: tone(880, 440)}, output, indent=2)
    output.write("\n")
