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
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        page.goto(f"{base}/ui/projects/native-shop/apps/web?tab=wire")
        key = page.get_by_placeholder("KEY", exact=True)
        value = page.get_by_placeholder("value", exact=True)
        key.fill("DRAFT_KEY")
        value.fill("draft-preserved")
        for width in (320, 390, 768, 1280):
            no_overflow(page, width)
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
        for width in (320, 390, 768, 1280):
            no_overflow(observer_page, width)
        assert not errors, errors
        print("PASS: native two-session dashboard updates, preserved draft, mobile widths")
        browser.close()


if __name__ == "__main__":
    main()
