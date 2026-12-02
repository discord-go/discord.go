# Live voice test results

## 2026-12-02: synthetic playback continuity

Two bots joined a voice channel with the recorder restricted to the music
bot's audio. No human speech was recorded. The runs used the local workspace
and do not establish behavior for the published modules.

- A 50-second tone produced 45.98 seconds of decoded WAV audio with the
  original recorder. Its gap counter did not correct for late packets, so its
  reported missing count cannot be treated as final packet loss.
- A subsequent attempt stalled during the music bot's DAVE handshake and did
  not play audio. This remains an intermittent interoperability issue. The
  client now applies a default handshake deadline to avoid waiting indefinitely.
- After adding packet reordering and Opus loss concealment, a 40-second tone
  produced a 39.98-second, non-silent WAV. Near the end of that run, the
  recorder reported 1,678 received packets, 321 unrecovered sequence gaps,
  and 358 late or duplicate arrivals. Gap counts use a bounded late-arrival
  window and do not establish where loss occurred. The WAV duration includes
  concealed audio; it is not evidence of loss-free delivery.
- A separate 25-second run used temporary receive-path instrumentation. All
  1,250 tone sends returned success; after the sender's SSRC was identified,
  the receiver saw 1,092 RTP packets for that sender and delivered all 1,092
  after transport and DAVE decryption, with no decryption failures for those
  packets. The recorder inserted 197 concealed frames and discarded 41 packets
  that arrived too late or were duplicates; the WAV lasted 24.96 seconds.
  The receive counter can exclude packets before SSRC identification. These
  observations place the observed gaps before the instrumented decryption
  stage, but do not distinguish network, relay, or local socket loss.
- In a separate 20-second comparison, recorder decoding and file writing were
  disabled. All 1,000 tone sends returned success; 874 matched RTP packets
  reached the instrumented receive loop and all 874 decrypted. This is
  consistent with the preceding run, but sequential tests cannot rule out
  differences in network conditions or isolate a specific cause.

These runs did not include a listener or a membership rejoin test. Repeat the
measurement across networks and voice regions before attributing the gaps.

## 2026-11-27: isolated synthetic audio and receiver rejoin

- **Build:** Go 1.22 workspace with unreleased local DAVE and MLS changes.
  This did not test the published nested module versions.
- **Setup:** two bots in a temporary voice channel hidden from `@everyone`.
  The sender used a synthetic encoded tone; the receiver compared decrypted
  Opus packets with that generated frame. No human audio was recorded and no
  messages were sent. The channel was removed and its removal verified.
- **Result:** both voice connections negotiated DAVE version 1. At the first
  success check, 24 matching packets had arrived after 29 successful sends.
  After the receiver left and rejoined, 20 further matching packets arrived;
  no received packet differed from the generated frame.
- **Limit:** these counters were sampled at different times and do not measure
  packet-loss rate or continuity. No human listener or long-duration recording
  was included. The packet gaps from the earlier test remain unresolved.

## 2026-11-25: listener and recorder rejoin

- **Build:** Go 1.22, repository workspace based on commit `cf45f2f` with
  then-unreleased local MLS and REST changes. Both bots used the local DAVE and MLS
  modules; this was not a test of the published `v0.18.0-walk` modules.
- **Participants:** one music bot, one recorder bot, and one consenting listener
  in a test voice channel. Both bots negotiated DAVE protocol version 1.
- **Recording:** the recorder announced the test in the channel chat and was
  configured to save only the music bot's audio. The output was 48 kHz stereo
  PCM WAV. The listener's speech was not written to the recording.
- **Playback setup:** direct playback initially failed with FFmpeg exit status
  8. The installed yt-dlp version received HTTP 403 for the media. A newer
  yt-dlp version was installed in a private temporary directory; it downloaded
  the requested track, and playback from that local file succeeded. A separate
  short FFmpeg check using the newer version's direct URL also succeeded.

### Results

1. **Baseline:** the listener confirmed they could hear the music. In an
   eight-second observation, the recorder wrote 6.48 seconds of non-silent
   audio, with RMS approximately -10.7 dBFS.
2. **Listener leaves and rejoins:** the listener confirmed hearing the song
   after returning. A fresh eight-second observation recorded 6.64 seconds of
   non-silent audio, with RMS approximately -11.5 dBFS.
3. **Recorder leaves and rejoins:** the recorder reconnected and resumed
   receiving audio. The listener confirmed that music remained audible after
   the recorder rejoined.
4. **Packet diagnosis:** in a later 36-second stable interval after restarting
   the music bot, 1,799 UDP sends returned success; 1,381 matching RTP sequence
   numbers appeared at the recorder's instrumented receive point. The other
   418 (23.2%) were not observed there. There were no DAVE or transport
   authentication errors in that stable interval. During an earlier recorder
   transition, 26 DAVE authentication failures occurred within about 50 ms
   before the stream stabilized. These observations do not identify whether
   the missing packets were lost on the network, at the Discord relay, or
   before the instrumented point in the receiver.

The rejoin and non-silent recording checks passed for this run. **Recording
continuity did not pass:** the audio duration and packet traces show missing
data. Repeat the packet comparison on another network or voice region before
attributing the loss. This single run does not establish behavior for all
membership transitions or provide a cryptographic security audit.
