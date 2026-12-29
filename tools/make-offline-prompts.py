"""Makes the sentence a device says after a wake word while Home Assistant is away
(echod/internal/feature/voice/say), one clip per screen language. Run it after changing a line below.

Spoken by Piper (https://github.com/OHF-Voice/piper1-gpl) with voices whose recordings are free to
ship (each voice's MODEL_CARD): LJSpeech (public domain) for English, Thorsten (CC0) for German.
Written as 8-bit mu-law at 16 kHz with the quiet trimmed off both ends; the daemon raises it to the
speaker's rate. A language with no clip here gets a tone, and the line on the screen.

To add a language, add its line below and pass its voice:

    python3 -m venv ~/piper-venv && . ~/piper-venv/bin/activate && pip install piper-tts soxr numpy
    # voices and their .onnx.json from huggingface.co/rhasspy/piper-voices
    python3 tools/make-offline-prompts.py en=en_US-ljspeech-high.onnx de=de_DE-thorsten-medium.onnx
"""
import os
import sys

import numpy as np
import soxr
from piper import PiperVoice

# The screen language (config.Screen.Language, without a variant) and what its voice is given to say.
# German is spelled as the German voice has to read it: "Home Assistant" as written comes out wrong.
LINES = {
    'en': "I can't reach Home Assistant.",
    'de': "Ich erreiche Hohm Assistent nicht.",
}

RATE = 16000
OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'echod', 'internal', 'feature', 'voice', 'say')


def speak(voice, text):
    """text spoken, as float samples at RATE."""
    parts, rate = [], None
    for chunk in voice.synthesize(text):
        parts.append(np.frombuffer(chunk.audio_int16_bytes, dtype=np.int16))
        rate = chunk.sample_rate
    audio = np.concatenate(parts).astype(np.float32) / 32768
    return soxr.resample(audio, rate, RATE)


def trim(audio):
    """audio without the quiet at either end, keeping 40 ms of each."""
    loud = np.nonzero(np.abs(audio) > 0.01 * max(np.max(np.abs(audio)), 1e-6))[0]
    if len(loud) == 0:
        return audio
    keep = RATE // 25
    return audio[max(loud[0] - keep, 0):loud[-1] + keep]


def ulaw(audio):
    """float samples as G.711 mu-law bytes, as echod's lib/g711 decodes them."""
    s = np.clip(audio, -1, 1) * 32767
    sign = np.where(s < 0, 0x80, 0).astype(np.int32)
    mag = np.minimum(np.abs(s).astype(np.int32), 32635) + 0x84
    exp = np.floor(np.log2(mag)).astype(np.int32) - 7
    exp = np.clip(exp, 0, 7)
    mant = (mag >> (exp + 3)) & 0x0F
    return (~(sign | (exp << 4) | mant) & 0xFF).astype(np.uint8).tobytes()


def main():
    voices = dict(a.split('=', 1) for a in sys.argv[1:] if '=' in a)
    if not voices or len(voices) != len(sys.argv) - 1 or not set(voices) <= set(LINES):
        sys.exit(__doc__)
    os.makedirs(OUT, exist_ok=True)
    for lang, model in voices.items():
        data = ulaw(trim(speak(PiperVoice.load(model), LINES[lang])))
        with open(os.path.join(OUT, lang + '.ulaw'), 'wb') as f:
            f.write(data)
        print('%s: %.1f seconds, %d bytes' % (lang, len(data) / RATE, len(data)))


if __name__ == '__main__':
    main()
