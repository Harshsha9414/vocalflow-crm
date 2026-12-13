// PCM tap for the eval recorder. Forwards mono Float32 frames to the main
// thread; all WAV encoding, resampling and hashing happens there.
class PCMTap extends AudioWorkletProcessor {
  process(inputs) {
    const input = inputs[0];
    if (!input || input.length === 0) return true;
    const channel = input[0];
    if (channel && channel.length) {
      // Copy: the buffer is recycled by the audio thread.
      this.port.postMessage(new Float32Array(channel));
    }
    return true;
  }
}

registerProcessor("pcm-tap", PCMTap);
