"""Exercise the actual embedded dashboard with SSE over real Chromium."""
import os
import shutil
import subprocess
import sys

from playwright.sync_api import sync_playwright, expect

url = sys.argv[1]
with sync_playwright() as p:
    executable = shutil.which("chromium") or shutil.which("google-chrome") or shutil.which("chromium-browser")
    launch = {"headless": True, "args": ["--no-sandbox"]}
    if executable and subprocess.run([executable, "--version"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False).returncode == 0:
        launch["executable_path"] = executable
    browser = p.chromium.launch(**launch)
    page = browser.new_page(viewport={"width": 1280, "height": 900})
    errors = []
    streams = []
    page.on("request", lambda request: streams.append(request.url) if request.url.endswith("/events") else None)
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.goto(url, wait_until="domcontentloaded")
    expect(page.locator("#connection")).to_have_text("Connected")
    expect(page.locator("#source-status")).to_have_text("Watching")
    expect(page.locator("#rows .resource-row")).to_have_count(50)
    expect(page.locator("#page-info")).to_have_text("1 / 2")
    if os.getenv("LUNCUR_DASHBOARD_SCREENSHOT"):
        page.screenshot(path=os.environ["LUNCUR_DASHBOARD_SCREENSHOT"] + "-desktop.png")
    page.locator("#next").click()
    expect(page.locator("#rows .resource-row")).to_have_count(17)
    page.locator("#previous").click()
    expect(page.locator("#rows .resource-row")).to_have_count(50)
    page.locator("#search").fill("fixture")
    expect(page.locator("#result-count")).to_have_text("67 of 67 items")
    page.set_viewport_size({"width": 390, "height": 844})
    target = page.locator('[data-key="applications/apps/fixture-030"]')
    target.locator("summary").click()
    expect(target.locator("details")).to_have_attribute("open", "")
    # Keep the filter focused while scrolling; a delta must not replace it.
    page.locator("#search").focus()
    target.scroll_into_view_if_needed()
    page.evaluate("""() => {
        window.__dashboardNode = document.querySelector('[data-key="applications/apps/fixture-030"]');
        window.__dashboardSearch = document.querySelector('#search');
        window.__dashboardScroll = window.scrollY;
        window.__dashboardDocument = 'preserved';
    }""")
    assert page.request.post(url + "/__test/update").ok
    expect(target.locator(".phase")).to_have_text("Ready")
    expect(target.locator(".summary")).to_have_text("2 / 2 available")
    expect(target.locator("details")).to_have_attribute("open", "")
    assert page.evaluate("""() => window.__dashboardDocument === 'preserved' &&
        window.__dashboardNode === document.querySelector('[data-key="applications/apps/fixture-030"]') &&
        window.__dashboardSearch === document.querySelector('#search') &&
        document.activeElement === window.__dashboardSearch &&
        Math.abs(window.__dashboardScroll - window.scrollY) <= 2"""), "DOM, focus or scroll was reset"
    expect(page.locator("#search")).to_have_value("fixture")
    # A quiet stream must survive beyond the 10s write deadline and 15s heartbeat.
    page.wait_for_timeout(16500)
    expect(page.locator("#connection")).to_have_text("Connected")
    assert len(streams) == 1, "healthy SSE stream reconnected during idle period"
    # Disconnect and change a resource; reconnect snapshot must converge without a page reload.
    assert page.request.post(url + "/__test/reconnect").ok
    expect(target.locator(".phase")).to_have_text("Suspended", timeout=12000)
    expect(page.locator("#connection")).to_have_text("Connected")
    expect(target.locator("details")).to_have_attribute("open", "")
    expect(page.locator("#search")).to_have_value("fixture")
    assert page.evaluate("window.__dashboardDocument === 'preserved'"), "page reloaded"
    assert page.request.post(url + "/__test/source-down").ok
    expect(page.locator("#source-status")).to_have_text("Unavailable")
    expect(page.locator("#connection-notice")).to_contain_text("incomplete or stale")
    page.locator('[data-kind="builds"]').click()
    expect(page.locator("#page-title")).to_have_text("Builds")
    expect(page.locator("#rows .name")).to_have_text("demo")
    expect(page.locator("#rows .phase")).to_have_text("Running")
    page.locator('[data-kind="applications"]').click()
    expect(page.locator("#rows .resource-row")).to_have_count(50)
    for width in (320, 360, 390, 768, 1280):
        page.set_viewport_size({"width": width, "height": 844})
        page.evaluate("window.scrollTo(0, 0)")
        assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth"), f"horizontal overflow at {width}px"
    page.set_viewport_size({"width": 390, "height": 844})
    page.evaluate("window.scrollTo(0, 0)")
    if os.getenv("LUNCUR_DASHBOARD_SCREENSHOT"):
        page.screenshot(path=os.environ["LUNCUR_DASHBOARD_SCREENSHOT"] + "-mobile.png")
    page.locator("#theme").click()
    expect(page.locator("html")).to_have_attribute("data-theme", "light")
    assert not errors, errors
    # Optional CronJob and Job tabs update on the same SSE connection.
    page.locator("#nav-cronjobs").click()
    expect(page.locator("#page-title")).to_have_text("CronJobs")
    expect(page.locator("#rows .resource-row")).to_have_count(1)
    expect(page.locator("#rows .name")).to_have_text("native-daily")
    page.locator("#nav-jobs").click()
    expect(page.locator("#page-title")).to_have_text("Jobs")
    expect(page.locator("#rows .resource-row")).to_have_count(1)
    expect(page.locator("#rows .name")).to_have_text("manual-import")
    expect(page.locator("#rows .summary")).to_have_text("0 / 1 completed")
    assert page.request.post(url + "/__test/job-done").ok
    expect(page.locator("#rows .phase")).to_have_text("Succeeded")
    expect(page.locator("#rows .summary")).to_have_text("1 / 1 completed")
    assert page.evaluate("window.__dashboardDocument === 'preserved'"), "Job update reloaded dashboard"
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth + 1"), "Job UI overflows mobile viewport"
    assert not errors, errors
    # The test gateway injects Authorization (not JavaScript). A permission
    # revocation on the real team handler must clear even previously open rows.
    team_url = sys.argv[2]
    team = browser.new_page(viewport={"width": 390, "height": 844}, ignore_https_errors=True)
    team.on("pageerror", lambda error: errors.append(str(error)))
    team.goto(team_url, wait_until="domcontentloaded")
    expect(team.locator("html")).to_have_attribute("data-team-mode", "true")
    expect(team.locator("html")).to_have_attribute("data-mutations", "true")
    expect(team.locator("#connection")).to_have_text("Connected")
    expect(team.locator("#rows .name")).to_have_text("private")
    expect(team.locator("#nav-jobs")).to_be_hidden()
    expect(team.locator("#nav-cronjobs")).to_be_hidden()
    team.locator("#rows summary").click()
    manage = team.locator("#rows .edit-app")
    manage.scroll_into_view_if_needed()
    team.evaluate("""() => {
        window.__teamRow = document.querySelector('#rows .resource-row');
        document.querySelector('#rows .edit-app').addEventListener('click', () => { window.__teamScroll = window.scrollY; }, {capture: true, once: true});
        window.__teamDocument = 'preserved';
    }""")
    manage.click()
    expect(team.locator("#mutation-form")).to_be_visible()
    team.locator("#mutation-replicas").fill("2")
    assert team.request.post(team_url + "/__test/external-change").ok
    expect(team.locator("#rows .image")).to_have_text("registry.example.com/app:external")
    expect(team.locator("#mutation-replicas")).to_have_value("2")
    team.locator("#mutation-apply").click()
    expect(team.locator("#mutation-status")).to_contain_text("resource changed")
    expect(team.locator("#mutation-replicas")).to_have_value("2")
    expect(team.locator("#mutation-apply")).to_be_disabled()
    team.locator("#mutation-reload").click()
    expect(team.locator("#mutation-form")).to_be_visible()
    team.locator("#mutation-replicas").fill("3")
    team.locator("#mutation-apply").click()
    expect(team.locator("#mutation-dialog")).not_to_be_visible()
    expect(team.locator("#rows .summary")).to_have_text("3 / 3 available")
    expect(team.locator("#rows details")).to_have_attribute("open", "")
    preserved = team.evaluate("""() => ({
        document: window.__teamDocument === 'preserved',
        row: window.__teamRow === document.querySelector('#rows .resource-row'),
        before: window.__teamScroll, after: window.scrollY,
        max: document.documentElement.scrollHeight - window.innerHeight
    })""")
    assert preserved["document"] and preserved["row"] and abs(min(preserved["before"], preserved["max"]) - preserved["after"]) <= 2, f"mutation reset row or scroll: {preserved}"
    manage.click()
    expect(team.locator("#mutation-form")).to_be_visible()
    team.locator("#mutation-action").select_option("environment")
    team.locator("#mutation-configmaps").fill("new-config")
    team.locator("#mutation-secrets").fill("new-secret-ref")
    team.locator("#mutation-apply").click()
    expect(team.locator("#mutation-dialog")).not_to_be_visible()
    manage.click()
    expect(team.locator("#mutation-form")).to_be_visible()
    team.locator("#mutation-action").select_option("environment")
    expect(team.locator("#mutation-configmaps")).to_have_value("new-config")
    expect(team.locator("#mutation-secrets")).to_have_value("new-secret-ref")
    team.locator("#mutation-action").select_option("release")
    team.locator("#mutation-release").fill("v1")
    expect(team.locator("#mutation-preview")).to_contain_text("v1")
    team.locator("#mutation-apply").click()
    expect(team.locator("#mutation-dialog")).not_to_be_visible()
    manage.click()
    expect(team.locator("#mutation-form")).to_be_visible()
    team.locator("#mutation-action").select_option("environment")
    expect(team.locator("#mutation-secrets")).to_have_value("new-secret-ref")
    for width in (320, 390, 768):
        team.set_viewport_size({"width": width, "height": 844})
        assert team.evaluate("document.querySelector('#mutation-dialog').scrollWidth <= document.querySelector('#mutation-dialog').clientWidth + 1"), f"editor overflow at {width}px"
    if os.getenv("LUNCUR_DASHBOARD_SCREENSHOT"):
        team.set_viewport_size({"width": 390, "height": 844})
        team.screenshot(path=os.environ["LUNCUR_DASHBOARD_SCREENSHOT"] + "-mutation-mobile.png")
    assert team.request.post(team_url + "/__test/revoke").ok
    expect(team.locator("#rows .resource-row")).to_have_count(0, timeout=45000)
    expect(team.locator("#metric-applications")).to_have_text("—")
    expect(team.locator("#mutation-dialog")).not_to_be_visible()
    expect(team.locator("#mutation-secrets")).to_have_value("")
    expect(team.locator("#connection-notice")).to_contain_text("authorized connection")
    expect(team.locator("#latest")).to_contain_text("data cleared")
    assert "private" not in team.locator("body").inner_text()
    assert not errors, errors
    browser.close()
print("Native dashboard Chromium: live deltas, scroll/focus/disclosure, reconnect, stale sources, pagination, mobile widths, guarded mutations, conflict preservation and team access revocation passed")
