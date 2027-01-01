"""Browser regression against an isolated Luncur test server."""
import os
import sys

from playwright.sync_api import expect, sync_playwright


def no_overflow(page, width):
    page.set_viewport_size({"width": width, "height": 800})
    dimensions = page.evaluate(
        "() => [document.documentElement.scrollWidth, innerWidth]"
    )
    assert dimensions[0] <= dimensions[1], (width, dimensions, page.url)


def deploy(page, base, status):
    assert page.request.post(f"{base}/__test/deploy?status={status}").status == 204


def main():
    base, cookie_name, cookie_value = sys.argv[1:]
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(
            executable_path=os.environ.get("LUNCUR_CHROMIUM") or None
        )
        context = browser.new_context(viewport={"width": 360, "height": 800})
        context.add_cookies([{"name": cookie_name, "value": cookie_value, "url": base}])
        page = context.new_page()
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        page.goto(f"{base}/ui/projects/web/apps/api?tab=wire")
        expect(page.locator("#workspace-menu")).to_be_hidden()
        page.get_by_role("button", name="Menu").click()
        expect(page.locator("#workspace-menu")).to_be_visible()
        page.get_by_role("button", name="Menu").click()
        expect(page.locator("#workspace-menu")).to_be_hidden()
        for width in (320, 360, 390, 768, 1280, 360):
            no_overflow(page, width)
        assert page.locator(".table-scroll").last.evaluate(
            "element => element.scrollWidth > element.clientWidth"
        )

        # A remote deploy updates state without replacing the editor or draft.
        key = page.get_by_placeholder("KEY", exact=True)
        value = page.get_by_placeholder("value", exact=True)
        key.fill("BROWSER_TEST")
        value.fill("preserve-this-value")
        deploy(page, base, "building")
        expect(page.locator('[data-live="app-state"] .status-building')).to_be_visible(
            timeout=10000
        )
        assert key.input_value() == "BROWSER_TEST"
        assert value.input_value() == "preserve-this-value"
        deploy(page, base, "live")
        expect(page.locator('[data-live="app-state"] .status-live')).to_be_visible(
            timeout=10000
        )

        # A real ENV POST updates only its card, keeping unrelated forms and scroll.
        page.locator('form[action$="/scale"] input[name="cpu"]').fill("123m")
        page.evaluate("window.testScale = document.querySelector('#app-scale-card')")
        button = page.locator('form[action$="/env"]').get_by_role("button", name="set")
        button.scroll_into_view_if_needed()
        page.evaluate("window.testNavigation = document.querySelector('#workspace-nav')")
        # Clicking the submit button can itself reveal it and scroll the
        # viewport. Measure the position at request dispatch, not before click.
        page.evaluate("""() => {
          document.body.addEventListener('htmx:beforeRequest', e => {
            if (e.detail.requestConfig?.verb === 'post') window.testScroll = scrollY;
          });
        }""")
        button.click()
        expect(page.locator('input[readonly][value="preserve-this-value"]')).to_be_attached()
        page.wait_for_timeout(400)
        assert page.evaluate("window.testNavigation === document.querySelector('#workspace-nav')")
        assert page.evaluate("window.testScale === document.querySelector('#app-scale-card')")
        assert page.locator('form[action$="/scale"] input[name="cpu"]').input_value() == "123m"
        assert page.evaluate("Math.abs(scrollY - window.testScroll) < 8"), page.evaluate("[scrollY, window.testScroll]")

        # HTMX tab navigation must retarget the live snapshot to Ship. New
        # deployments and state transitions appear in the history table.
        page.locator('.tab-link[href="?tab=ship"]').click()
        expect(page.get_by_role("heading", name="Deploy history")).to_be_visible()
        deploy(page, base, "building")
        expect(page.locator('#deploy-4 .status-building')).to_be_visible(timeout=10000)
        for width in (320, 390, 768, 1280):
            no_overflow(page, width)
        page.goto(f"{base}/ui/projects/web")
        for width in (320, 390, 768, 1280):
            no_overflow(page, width)
        assert not errors, errors
        print("PASS: mobile widths, menu, local table scrolling, live deployment transitions, preserved draft and ENV save scroll, Ship tab refresh")
        browser.close()


if __name__ == "__main__":
    main()
