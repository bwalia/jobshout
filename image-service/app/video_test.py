"""Unit tests for the video pipeline's pure parts and its job queue.

No model, GPU or ffmpeg is touched. Run with: python -m unittest app.video_test
"""

from __future__ import annotations

import json
import tempfile
import time
import unittest
from pathlib import Path

from app import config, video


def request(job_id: str = "", shots: int = 2) -> dict:
    return {"id": job_id, "shots": [{"narration": f"line {i}", "visual": f"scene {i}"} for i in range(shots)]}


class PureHelperTests(unittest.TestCase):
    def test_clip_frames_sit_on_the_8n_plus_1_grid_within_bounds(self) -> None:
        for seconds in (0.1, 1.0, 2.3, 4.0, 5.0, 30.0):
            frames = video.clip_frames(seconds)
            self.assertEqual((frames - 1) % 8, 0, seconds)
            self.assertGreaterEqual(frames, 25)
            self.assertLessEqual(frames, config.VIDEO_MAX_CLIP_FRAMES)
        self.assertEqual(video.clip_frames(4.0), 97)

    def test_short_narration_still_gets_a_watchable_shot(self) -> None:
        self.assertEqual(video.shot_seconds(0.4), video.MIN_SHOT)
        self.assertAlmostEqual(video.shot_seconds(6.0), 6.0 + video.AUDIO_LEAD + video.SHOT_TAIL)

    def test_captions_cover_the_narration_exactly_once(self) -> None:
        text = "For two hundred years, this lighthouse has guided sailors home through storms that swallowed ships."
        cues = video.caption_cues(text, 0.15, 6.0)
        self.assertEqual(" ".join(c[2] for c in cues), text)
        self.assertAlmostEqual(cues[0][0], 0.15)
        self.assertAlmostEqual(cues[-1][1], 6.15)
        for (_, end, _), (start, _, _) in zip(cues, cues[1:]):
            self.assertAlmostEqual(end, start)
        self.assertTrue(all(len(c[2].split()) <= 7 for c in cues))
        # Breaks at the comma once the line is long enough.
        self.assertEqual(cues[0][2], "For two hundred years,")

    def test_srt_timestamps(self) -> None:
        out = video.srt([(0.15, 1.5, "Hello"), (3661.0, 3662.25, "there")])
        self.assertIn("1\n00:00:00,150 --> 00:00:01,500\nHello\n", out)
        self.assertIn("2\n01:01:01,000 --> 01:01:02,250\nthere\n", out)

    def test_ids_and_voices_are_validated(self) -> None:
        self.assertTrue(video.valid_id("8a1b2c3d-0000-4000-8000-000000000000"))
        self.assertFalse(video.valid_id("../../etc"))
        self.assertFalse(video.valid_id("short"))
        self.assertTrue(video.valid_voice("bf_emma"))
        self.assertFalse(video.valid_voice("--voice"))

    def test_product_fields_and_a_missing_photo_draw_instead(self) -> None:
        job = {"id": "prodtest1", "request": {
            "id": "prodtest1", "kind": "product", "product_name": "Acme",
            "product_image": "",
            "shots": [{"narration": "a", "visual": "b", "shows_product": True}],
        }}
        with tempfile.TemporaryDirectory() as d:
            render = video._Render(job, Path(d), lambda **kw: None)
            self.assertEqual(render.kind, "product")
            self.assertEqual(render.product_name, "Acme")
            # No photo supplied: fall back to a drawn product, no hero shots.
            self.assertIsNone(render._product_still())
            self.assertEqual(render.product_shots, set())


class QueueTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)

    def tearDown(self) -> None:
        self.tmp.cleanup()

    def test_a_repeated_id_returns_the_existing_job(self) -> None:
        r = video.VideoRenderer(self.root)
        first, created = r.submit(request("job-00000001"))
        again, created_again = r.submit(request("job-00000001"))
        self.assertTrue(created)
        self.assertFalse(created_again)
        self.assertIs(first, again)
        self.assertEqual(json.loads((self.root / "job-00000001" / "job.json").read_text())["status"], video.QUEUED)

    def test_the_queue_refuses_work_beyond_its_limit(self) -> None:
        r = video.VideoRenderer(self.root)
        for i in range(config.VIDEO_MAX_QUEUE + 1):
            r.submit(request(f"job-{i:08d}"))
        with self.assertRaises(video.QueueFull):
            r.submit(request("job-overflow"))

    def test_a_restart_requeues_interrupted_jobs_and_gives_up_on_repeat_offenders(self) -> None:
        r = video.VideoRenderer(self.root)
        retry, _ = r.submit(request("job-retry001"))
        crash, _ = r.submit(request("job-crash001"))
        r._update(retry, status=video.RUNNING, attempts=1)
        r._update(crash, status=video.RUNNING, attempts=config.VIDEO_MAX_ATTEMPTS)

        after = video.VideoRenderer(self.root)
        after._load()
        self.assertEqual(after.get("job-retry001")["status"], video.QUEUED)
        self.assertEqual(after._queue.get_nowait(), "job-retry001")
        self.assertEqual(after.get("job-crash001")["status"], video.FAILED)

    def test_old_finished_jobs_are_pruned_with_their_files(self) -> None:
        r = video.VideoRenderer(self.root)
        old, _ = r.submit(request("job-old00001"))
        r._update(old, status=video.DONE, finished_at=time.time() - (config.VIDEO_KEEP_DAYS + 1) * 86400)
        r.prune()
        self.assertIsNone(r.get("job-old00001"))
        self.assertFalse((self.root / "job-old00001").exists())

    def test_one_collector_at_a_time_until_its_lease_runs_out(self) -> None:
        r = video.VideoRenderer(self.root)
        job, _ = r.submit(request("job-claim001"))
        self.assertIsNone(r.claim("job-claim001", "a", 60), "nothing to collect before it is done")
        r._update(job, status=video.DONE)
        self.assertTrue(r.claim("job-claim001", "a", 60))
        self.assertFalse(r.claim("job-claim001", "b", 60), "a second replica must stand down")
        self.assertTrue(r.claim("job-claim001", "a", 60), "the holder may renew")
        r._update(job, claim_until=time.time() - 1)
        self.assertTrue(r.claim("job-claim001", "b", 60), "an expired lease is up for grabs")

    def test_cancelling_a_queued_job_means_it_never_renders(self) -> None:
        r = video.VideoRenderer(self.root)
        r.submit(request("job-cancel01"))
        self.assertEqual(r.cancel("job-cancel01")["status"], video.CANCELLED)
        self.assertIsNone(r.cancel("job-unknown1"))
        # The worker skips anything no longer queued; the queue limit no longer counts it.
        waiting = [j for j in r.list() if j["status"] in (video.QUEUED, video.RUNNING)]
        self.assertEqual(waiting, [])

    def test_a_running_job_is_flagged_and_stops_at_its_next_step(self) -> None:
        r = video.VideoRenderer(self.root)
        job, _ = r.submit(request("job-cancel02"))
        r._update(job, status=video.RUNNING)
        r.cancel("job-cancel02")
        self.assertTrue(job["cancel_requested"])
        render = video._Render(job, self.root / "job-cancel02", lambda **kw: None)
        with self.assertRaises(video.Cancelled):
            render._progress(0, 1, 0, "narration", "x")

    def test_a_cancel_survives_a_restart(self) -> None:
        r = video.VideoRenderer(self.root)
        job, _ = r.submit(request("job-cancel03"))
        r._update(job, status=video.RUNNING, attempts=1)
        r.cancel("job-cancel03")
        after = video.VideoRenderer(self.root)
        after._load()
        self.assertEqual(after.get("job-cancel03")["status"], video.CANCELLED)
        self.assertTrue(after._queue.empty(), "a cancelled job must not be requeued")

    def test_the_api_view_hides_the_request(self) -> None:
        job, _ = video.VideoRenderer(self.root).submit(request("job-public01"))
        self.assertNotIn("request", video.public(job))
        self.assertEqual(video.public(job)["shots"], 2)


FAKE_KEY = "-".join(["test", "omni", "key"])  # built at runtime: not a credential


def omni_request_dict(job_id: str, shots: int = 2) -> dict:
    req = request(job_id, shots)
    req.update(motion=True, motion_engine="omni", omni_model="gemini-omni-test")
    return req


class OmniTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)

    def tearDown(self) -> None:
        self.tmp.cleanup()

    def test_clip_length_is_the_shot_within_the_models_limits(self) -> None:
        self.assertEqual(video.omni_seconds(2.0), 3)
        self.assertEqual(video.omni_seconds(6.2), 7)
        self.assertEqual(video.omni_seconds(40.0), 15)

    def test_request_animates_the_still_as_the_first_frame(self) -> None:
        body = video.omni_request("m", "AAAA", "p", portrait=True, seconds=7)
        self.assertEqual(body["model"], "m")
        self.assertEqual(body["input"][0], {"type": "image", "data": "AAAA", "mime_type": "image/png"})
        self.assertEqual(body["input"][1], {"type": "text", "text": "p"})
        fmt = body["response_format"]
        self.assertEqual((fmt["type"], fmt["aspect_ratio"], fmt["duration"], fmt["resolution"]),
                         ("video", "9:16", "7s", "720p"))
        self.assertEqual(body["generation_config"]["video_config"]["task"], "image_to_video")
        self.assertFalse(body["store"])
        self.assertEqual(video.omni_request("m", "A", "p", False, 3)["response_format"]["aspect_ratio"], "16:9")

    def test_response_inline_video_uri_and_refusal(self) -> None:
        mp4 = b"\x00\x00\x00\x20ftypisom"
        resp = {"status": "completed", "steps": [
            {"type": "thought", "content": [{"type": "thought", "text": "…"}]},
            {"type": "model_output", "content": [
                {"type": "video", "mime_type": "video/mp4", "data": video.base64.b64encode(mp4).decode()}]},
        ]}
        self.assertEqual(video.omni_video(resp), (mp4, ""))
        uri = {"steps": [{"type": "model_output", "content": [{"type": "video", "uri": "https://x/files/1"}]}]}
        self.assertEqual(video.omni_video(uri), (None, "https://x/files/1"))
        with self.assertRaisesRegex(video.RenderError, "no video"):
            video.omni_video({"status": "completed", "steps": [{"type": "model_output", "content": []}]})
        with self.assertRaisesRegex(video.RenderError, "failed"):
            video.omni_video({"status": "failed"})

    def test_the_key_is_never_written_or_returned(self) -> None:
        r = video.VideoRenderer(self.root)
        req = omni_request_dict("job-omni0001")
        req["omni_api_key"] = FAKE_KEY  # even if a caller leaves it in
        job, _ = r.submit(req, omni_api_key=FAKE_KEY)
        on_disk = (self.root / "job-omni0001" / "job.json").read_text()
        self.assertNotIn(FAKE_KEY, on_disk)
        self.assertNotIn(FAKE_KEY, json.dumps(video.public(job)))
        self.assertEqual(r._secrets["job-omni0001"], FAKE_KEY)
        r.cancel("job-omni0001")
        self.assertNotIn("job-omni0001", r._secrets, "a cancelled job drops its key")

    def test_engine_choice_and_fallback_when_the_key_is_gone(self) -> None:
        job = {"id": "job-omni0002", "request": omni_request_dict("job-omni0002")}
        render = video._Render(job, self.root, lambda **kw: None, omni_api_key=FAKE_KEY)
        self.assertEqual((render.engine, render.motion_model), ("omni", "gemini-omni-test"))

        resumed = video._Render(job, self.root, lambda **kw: None)
        self.assertNotEqual(resumed.engine, "omni")
        self.assertIn("key is gone after a service restart", resumed.notes[0])

        job["request"]["motion"] = False
        stills = video._Render(job, self.root, lambda **kw: None, omni_api_key=FAKE_KEY)
        self.assertEqual((stills.engine, stills.motion), ("", False))

    def test_every_shot_is_animated_and_a_failure_keeps_its_still(self) -> None:
        job = {"id": "job-omni0003", "request": omni_request_dict("job-omni0003", shots=4)}
        render = video._Render(job, self.root, lambda **kw: None, omni_api_key=FAKE_KEY)
        for i in range(4):
            (self.root / f"still_{i:02d}.png").write_bytes(b"png")
        render.product_shots = {3}
        calls = []

        def fake_generate(key: str, body: dict) -> bytes:
            calls.append(body["response_format"]["duration"])
            self.assertEqual(key, FAKE_KEY)
            if "scene 1" in body["input"][1]["text"]:
                raise video.RenderError("Omni returned 400: blocked")
            return b"mp4"

        original = video.omni_generate
        video.omni_generate = fake_generate
        try:
            clips = render.animate([4.0, 4.0, 9.6, 4.0])
        finally:
            video.omni_generate = original
        self.assertEqual(len(calls), 3, "the product shot keeps its photo; a 400 is not retried")
        self.assertIsNotNone(clips[0])
        self.assertIsNone(clips[1])
        self.assertIsNotNone(clips[2])
        self.assertIsNone(clips[3])
        self.assertEqual(render.billed_seconds, 5 + 11)
        self.assertTrue(any("shot 2: Gemini Omni Flash failed" in n for n in render.notes))


if __name__ == "__main__":
    unittest.main()
