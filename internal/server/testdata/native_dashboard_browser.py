"""Browser journey for the merged native dashboard."""
import os
import sys

from playwright.sync_api import expect, sync_playwright


def no_overflow(page, width):
    page.set_viewport_size({"width": width, "height": 800})
    dimensions = page.evaluate("() => [document.documentElement.scrollWidth, innerWidth]")
    assert dimensions[0] <= dimensions[1], (width, dimensions, page.url)


def main():
    base, cookie_name, cookie_value = sys.argv[1:]
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(executable_path=os.environ.get("LUNCUR_CHROMIUM") or None)
        editor = browser.new_context(viewport={"width": 390, "height": 800})
        observer = browser.new_context(viewport={"width": 1280, "height": 800})
        for context in (editor, observer):
            context.add_cookies([{"name": cookie_name, "value": cookie_value, "url": base}])
        page = editor.new_page()
        page.on("dialog", lambda dialog: dialog.accept())
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        page.goto(f"{base}/ui/projects/native-shop/apps/web?tab=wire")
        key = page.get_by_placeholder("KEY", exact=True)
        value = page.get_by_placeholder("value", exact=True)
        key.fill("DRAFT_KEY")
        value.fill("draft-preserved")
        for width in (320, 390, 768, 1280):
            no_overflow(page, width)

        # Passive observer sees native status transitions; editor draft survives.
        observer_page = observer.new_page()
        observer_page.goto(f"{base}/ui/projects/native-shop/apps/web")
        expect(observer_page.get_by_text("Running in the native runtime")).to_be_visible()
        assert observer_page.request.post(f"{base}/__test/native-status?status=Progressing").status == 204
        expect(page.locator('[data-live="app-state"] .status-deploying').first).to_be_visible(timeout=10000)
        assert key.input_value() == "DRAFT_KEY"
        assert value.input_value() == "draft-preserved"
        assert observer_page.request.post(f"{base}/__test/native-status?status=Failed").status == 204
        expect(page.locator('[data-live="app-state"] .status-failed').first).to_be_visible(timeout=10000)
        assert key.input_value() == "DRAFT_KEY"
        assert value.input_value() == "draft-preserved"
        assert observer_page.request.post(f"{base}/__test/native-status?status=Ready").status == 204

        # ENV save from rendered Wire form.
        key.fill("BROWSER_ENV")
        value.fill("persisted")
        page.locator('form[action$="/env"]').get_by_role("button", name="set").click()
        expect(page.locator('input[readonly][value="persisted"]')).to_be_attached(timeout=10000)

        # Invalid scale recovers with an accessible error banner, then valid scale saves.
        scale_form = page.locator('form[action$="/scale"]')
        scale_form.locator('input[name="replicas"]').fill("2")
        scale_form.locator('input[name="cpu"]').fill("not-a-quantity")
        scale_form.get_by_role("button", name="scale").click()
        expect(page.locator("#hx-err")).to_contain_text("request failed", timeout=10000)
        scale_form.locator('input[name="cpu"]').fill("250m")
        scale_form.get_by_role("button", name="scale").click()
        expect(page.locator('form[action$="/scale"] input[name="cpu"]')).to_have_value("250m", timeout=10000)

        # Ship tab: deploy image with duplicate-submit prevention.
        page.locator('.tab-link[href="?tab=ship"]').click()
        expect(page.get_by_role("heading", name="Deploy image")).to_be_visible()
        expect(page.locator("#app-deploy-card .cli-echo")).to_contain_text("luncur deploy web --image")
        deploy_form = page.locator('form[action$="/deploy-image"]')
        deploy_form.locator('input[name="image"]').fill("nginx:4")
        page.evaluate("""() => {
          const btn = document.querySelector('form[action$="/deploy-image"] button[type="submit"]');
          btn.click();
          btn.click();
        }""")
        page.wait_for_timeout(700)
        expect(page.locator('[data-live="deploy-history-live"] code[title="nginx:4"]')).to_have_count(1, timeout=10000)

        # Promote an active canary rollout.
        assert page.request.post(f"{base}/__test/start-rollout?reset=1").status == 204
        page.reload()
        expect(page.get_by_role("heading", name="canary rollout")).to_be_visible()
        page.get_by_role("button", name="promote now").click()
        expect(page.locator("#rollout")).to_contain_text("promote-requested", timeout=10000)

        # Abort the next rollout.
        assert page.request.post(f"{base}/__test/start-rollout?reset=1").status == 204
        page.reload()
        page.get_by_role("button", name="abort").click()
        expect(page.locator("#rollout")).to_contain_text("abort-requested", timeout=10000)

        # Roll back an older live deploy from the rendered history table.
        page.get_by_role("button", name="rollback").first.click()
        expect(page.locator('[data-live="deploy-history-live"]')).to_contain_text("rollback of #", timeout=10000)

        for width in (320, 390, 768, 1280):
            no_overflow(page, width)
            no_overflow(observer_page, width)
        assert not errors, errors
        print("PASS: native deploy/ENV/scale/promote/abort/rollback, duplicate submit guard, error recovery, draft, mobile widths")
        browser.close()


if __name__ == "__main__":
    main()
