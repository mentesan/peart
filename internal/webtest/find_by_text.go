// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"fmt"

	"github.com/chromedp/chromedp"
)

// This file is about one family of searches and why it needs its own waits.
//
// chromedp can wait for a CSS selector, and this package has ClickWhenStill, chromedp.WaitVisible
// and WaitFor built on that. A search by literal selector is therefore waitable: chaining on its
// result is safe because a wait exists that guarantees the node.
//
// A search by predicate is not. CSS matches no text content, so there is no wait for "the row whose
// own textContent contains X", which is exactly what Array.prototype.find and Element.closest are
// used for here. Chaining on one of those is reading before the effect, with no net available:
// .find returns undefined when the row has not rendered, and the next link throws
// "TypeError: Cannot read properties of undefined", which is a red test and not a wait
// (task A-MISSING-NODE-DOES-NOT-THROW).
//
// The fix has two halves, and neither works alone. The expression is optional-chained so a missing
// node yields undefined instead of throwing -- that is what makes it pollable. The caller wraps it
// in WaitFor, which waits waitHelperLimit and, on giving up, names what it wanted and what it last
// saw -- that is what keeps the failure legible. An expression made pollable and then waited on by
// nobody would trade the TypeError for a silent false, which is the worse repair.

// RowButtonExpr locates the button whose own trimmed text is buttonText, inside the first rowsSel
// element whose own text contains rowText. Sixteen call sites wrote this by hand before it existed,
// and every one of them chained straight off the row. Each step here is optional-chained, so an
// unrendered row yields undefined rather than throwing from the next link.
func RowButtonExpr(rowsSel, rowText, buttonText string) string {
	return fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll(%q))
			.find((row) => row.textContent.includes(%q))
			?.querySelectorAll("button") ?? []
	).find((b) => b.textContent.trim() === %q)`, rowsSel, rowText, buttonText)
}

// RowChildExpr is RowButtonExpr for a child found by its own CSS selector rather than by its text.
func RowChildExpr(rowsSel, rowText, childSel string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(%q))
		.find((row) => row.textContent.includes(%q))
		?.querySelector(%q)`, rowsSel, rowText, childSel)
}

// ButtonInExpr locates the button whose own trimmed text is buttonText inside containerSel, which
// is an ordinary selector and so may itself be missing: optional-chained for the same reason.
func ButtonInExpr(containerSel, buttonText string) string {
	return fmt.Sprintf(`Array.from(document.querySelector(%q)?.querySelectorAll("button") ?? [])
		.find((b) => b.textContent.trim() === %q)`, containerSel, buttonText)
}

// RowExpr is the row itself: the first rowsSel element whose own text contains rowText.
func RowExpr(rowsSel, rowText string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(%q)).find((row) => row.textContent.includes(%q))`,
		rowsSel, rowText)
}

// ButtonTextExpr locates, among every element matching sel, the one whose own trimmed text is
// buttonText. Array.prototype.find returns undefined when nothing matches, which is the whole
// point: it is the caller's wait, not this expression, that decides how long to keep asking.
func ButtonTextExpr(sel, buttonText string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(%q)).find((b) => b.textContent.trim() === %q)`,
		sel, buttonText)
}

// RowTextsExpr is what the page did have when a row search found nothing: every rowsSel element's
// own text, trimmed and capped. It is what tells "the rows have not rendered" apart from "they
// rendered and none of them says that", which is the whole difference when a wait gives up.
func RowTextsExpr(rowsSel string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(%q)).map((r) => r.textContent.trim().slice(0, 80))`,
		rowsSel)
}

// ClickFound waits until expr yields an element and clicks it in the same evaluation, so nothing
// can remove the node between finding it and using it. what is what the failure will name.
func ClickFound(what, expr string) chromedp.Action {
	return ClickFoundSeeing(what, expr, "null")
}

// ClickFoundSeeing is ClickFound with seenExpr evaluated on every attempt and reported by WaitFor
// when it gives up. Worth the extra expression whenever the page can say why the search missed.
func ClickFoundSeeing(what, expr, seenExpr string) chromedp.Action {
	return WaitFor(what, fmt.Sprintf(`(() => {
		const el = %s;
		if (!el) { return {done: false, seen: %s}; }
		el.click();
		return {done: true, seen: true};
	})()`, expr, seenExpr))
}

// ClickRowButton waits for the button named buttonText inside the rowsSel row whose own text
// contains rowText, and clicks it. On giving up it says which rows it did see.
func ClickRowButton(rowsSel, rowText, buttonText string) chromedp.Action {
	return ClickFoundSeeing(
		fmt.Sprintf("the %q button in the %s row containing %q", buttonText, rowsSel, rowText),
		RowButtonExpr(rowsSel, rowText, buttonText),
		RowTextsExpr(rowsSel),
	)
}

// ClickRowChild is ClickRowButton for a child found by its own CSS selector.
func ClickRowChild(rowsSel, rowText, childSel string) chromedp.Action {
	return ClickFoundSeeing(
		fmt.Sprintf("%s in the %s row containing %q", childSel, rowsSel, rowText),
		RowChildExpr(rowsSel, rowText, childSel),
		RowTextsExpr(rowsSel),
	)
}

// ClickFormSubmit clicks the submit button of the form that owns fieldSel. Reached from the field
// rather than from a wrapper class because these forms carry none of their own any more (task
// FRAMEWORKS-RESTYLE-2), and .closest is a walk upwards that no selector wait can stand in for.
func ClickFormSubmit(fieldSel string) chromedp.Action {
	return ClickFound(
		fmt.Sprintf("the submit button of the form owning %s", fieldSel),
		fmt.Sprintf(`document.querySelector(%q)?.closest("form")?.querySelector('button[type="submit"]')`, fieldSel),
	)
}

// EvalFound waits until expr yields something other than null or undefined, then stores that value
// in out. For a read whose absence means "not yet", where an assertion on the zero value would
// report the wrong thing.
func EvalFound(what, expr string, out any) chromedp.Action {
	return chromedp.Tasks{
		WaitFor(what, fmt.Sprintf(`(() => {
			const v = %s;
			return {done: v !== null && v !== undefined, seen: v === undefined ? null : v};
		})()`, expr)),
		chromedp.Evaluate(expr, out),
	}
}

// SelectOptionWithValuePrefix picks, in the select at sel, the first option whose value starts
// with prefix, and fires the change event the component listens for. The option is matched by its
// own value, not by a selector, so the wait is here: two call sites polled for the option's
// existence and then assigned in a separate evaluation, which reads the list twice and chains on
// the second read regardless of what the first one found.
func SelectOptionWithValuePrefix(sel, prefix string) chromedp.Action {
	return WaitFor(fmt.Sprintf("an option starting with %q in %s", prefix, sel), fmt.Sprintf(`(() => {
		const select = document.querySelector(%q);
		const option = select && Array.from(select.options).find((o) => o.value.startsWith(%q));
		if (!option) {
			return {done: false, seen: select ? Array.from(select.options).map((o) => o.value) : null};
		}
		select.value = option.value;
		select.dispatchEvent(new Event("change", { bubbles: true }));
		return {done: true, seen: option.value};
	})()`, sel, prefix))
}
