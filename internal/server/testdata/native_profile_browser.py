"""Browser journey against the actual stateless native profile handler."""
import os
import sys

from playwright.sync_api import expect, sync_playwright


def no_overflow(page, width):
    page.set_viewport_size({"width": width, "height": 800})
    dimensions = page.evaluate("() => [document.documentElement.scrollWidth, innerWidth]")
    assert dimensions[0] <= dimensions[1], (width, dimensions, page.url)


def main():
    base = sys.argv[1]
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(executable_path=os.environ.get("LUNCUR_CHROMIUM") or None)
        headers = {"Authorization": "Bearer browser-test"}
        editor = browser.new_context(viewport={"width": 390, "height": 800}, extra_http_headers=headers)
        observer = browser.new_context(viewport={"width": 1280, "height": 800}, extra_http_headers=headers)
        page = editor.new_page()
        observer_page = observer.new_page()
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        observer_page.on("pageerror", lambda error: errors.append(str(error)))
        page.goto(f"{base}/ui/")
        expect(page.get_by_role("heading", name="luncur")).to_be_visible()
        expect(page.locator('[data-app="web"]')).to_be_visible()
        assert page.locator("a").count() > 0
        assert page.locator("form").count() >= 2
        assert page.locator("button").count() >= 2
        assert page.locator("input").count() >= 4
        observer_page.goto(f"{base}/ui/")
        expect(observer_page.locator('[data-app="web"]')).to_be_visible()
        observer_page.wait_for_function("() => window.__nativeSSE && window.__nativeSSE.size > 0")
        page.wait_for_function("() => window.__nativeSSE && window.__nativeSSE.size > 0")
        for width in (320, 390, 768, 1280):
            no_overflow(page, width)
            no_overflow(observer_page, width)

        deploy_form = page.locator('form[data-action="deploy"]')
        deploy_form.locator('input[name="image"]').fill("nginx:2")
        deploy_form.get_by_role("button", name="Deploy").click()
        expect(page.locator('input[name="image"]')).to_have_value("nginx:2", timeout=10000)
        expect(observer_page.locator('input[name="image"]')).to_have_value("nginx:2", timeout=10000)

        scale_form = page.locator('form[data-action="scale"]')
        scale_form.locator('input[name="replicas"]').fill("3")
        scale_form.get_by_role("button", name="Scale").click()
        expect(page.locator('input[name="replicas"]')).to_have_value("3", timeout=10000)
        expect(observer_page.locator('input[name="replicas"]')).to_have_value("3", timeout=10000)

        page.evaluate("""() => {
          const form = document.querySelector('form[data-action="scale"]');
          form.noValidate = true;
          form.querySelector('input[name="replicas"]').value = '-1';
          form.querySelector('button[type="submit"]').click();
        }""")
        expect(page.locator("#native-error")).to_contain_text("invalid", timeout=10000)
        retry = page.locator('form[data-action="scale"]')
        retry.locator('input[name="replicas"]').fill("2")
        retry.get_by_role("button", name="Scale").click()
        expect(page.locator('input[name="replicas"]')).to_have_value("2", timeout=10000)
        expect(page.locator("#native-error")).to_have_count(0)

        # A remote scale refreshes the page but keeps a dirty local draft,
        # original preconditions and keyboard focus.
        image_form = page.locator('form[data-action="deploy"]')
        old_rv = image_form.locator('input[name="rv"]').input_value()
        image_input = image_form.locator('input[name="image"]')
        image_input.fill("nginx:draft")
        observer_form = observer_page.locator('form[data-action="scale"]')
        observer_form.locator('input[name="replicas"]').fill("4")
        observer_form.get_by_role("button", name="Scale").click()
        expect(observer_page.locator('input[name="replicas"]')).to_have_value("4", timeout=10000)
        expect(page.locator('input[name="replicas"]')).to_have_value("4", timeout=10000)
        expect(page.locator('input[name="image"]')).to_have_value("nginx:draft", timeout=10000)
        assert page.locator('form[data-action="deploy"] input[name="rv"]').input_value() == old_rv
        assert page.evaluate("() => document.activeElement && document.activeElement.name") == "image"

        for width in (320, 390, 768, 1280):
            no_overflow(page, width)
            no_overflow(observer_page, width)
        assert not errors, errors
        print("PASS: actual native profile deploy/scale actions, error recovery, SSE passive refresh, mobile widths")
        browser.close()


if __name__ == "__main__":
    main()
