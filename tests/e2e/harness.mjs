export async function installFakeMic(page) {
  await page.addInitScript(() => {
    const orig = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
    window.__fakeMicStream = null;
    navigator.mediaDevices.getUserMedia = async (constraints) => {
      if (!constraints || !constraints.audio) return orig(constraints);
      if (window.__fakeMicStream) return window.__fakeMicStream;
      const ctx = new AudioContext();
      await ctx.resume();
      const res = await fetch("/e2e-speech.wav");
      const buf = await ctx.decodeAudioData(await res.arrayBuffer());
      const src = ctx.createBufferSource();
      src.buffer = buf;
      src.loop = true;
      const dest = ctx.createMediaStreamDestination();
      src.connect(dest);
      src.start();
      window.__fakeMicStream = dest.stream;
      return dest.stream;
    };
  });
  await page.route("**/e2e-speech.wav", (route) =>
    route.fulfill({ path: "/tmp/cmd_loop.wav", contentType: "audio/wav" }),
  );
}
