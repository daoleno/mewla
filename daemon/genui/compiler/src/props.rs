//! A card's props against its components': a prop a component of nsh/base or nsh/base/plot does not take is an
//! error, naming the props it does take. NSH's runtime only logs it (`log::warn!`), where neither the person nor the
//! agent sees it, and the prop does nothing: `<Dot y={…}>` drew no dots, as Dot's values are `value`. So is a `Bar` in
//! a `Plot` with no scale given (`xScale` / `yScale`): bars stand in a band scale's bands, and a plot of numbers has none,
//! so they drew nothing either.
use std::collections::{BTreeSet, HashMap};

use nsh_core::element::{HOST_PROPS, PropKind, Registry};
use oxc::{
    allocator::Allocator,
    ast::ast::{
        ImportDeclarationSpecifier, JSXAttributeItem, JSXAttributeName, JSXElement, JSXElementName, JSXOpeningElement,
        Statement,
    },
    ast_visit::{Visit, walk},
    parser::Parser,
    span::SourceType,
};

/// A component's props as TSX writes them: its own, its events' handlers (`onHoverChange`) and its host's.
struct Takes {
    own: Vec<String>,
    all: BTreeSet<String>,
}

fn components(registry: &Registry) -> HashMap<(String, String), Takes> {
    let mut out = HashMap::new();
    for set in registry.sets() {
        let Some(specifier) = set.specifier() else { continue };
        for spec in set.specs() {
            // Rows (`List`'s `each` and its renderer) are props TSX spells otherwise: leave such a component be.
            if spec.props.iter().any(|p| matches!(p.kind, PropKind::Items)) {
                continue;
            }
            let own: Vec<String> = spec
                .props
                .iter()
                .filter(|p| !matches!(p.kind, PropKind::Children))
                .map(|p| p.name.to_owned())
                .chain(spec.events.iter().map(|e| handler(e.name)))
                .collect();
            let mut all: BTreeSet<String> = own.iter().cloned().collect();
            all.extend(spec.props.iter().map(|p| p.name.to_owned()));
            all.extend(HOST_PROPS.iter().map(|p| (*p).to_owned()));
            all.extend(["key", "ref", "children"].map(str::to_owned));
            out.insert((specifier.to_owned(), spec.export.clone()), Takes { own, all });
        }
    }
    out
}

/// `hoverChange` -> `onHoverChange`, as NSH names an event's handler.
fn handler(event: &str) -> String {
    let mut chars = event.chars();
    match chars.next() {
        Some(first) => format!("on{}{}", first.to_ascii_uppercase(), chars.as_str()),
        None => "on".to_owned(),
    }
}

struct Check<'s> {
    name: &'s str,
    source: &'s str,
    known: HashMap<(String, String), Takes>,
    imported: HashMap<String, (String, String)>,
    problems: Vec<String>,
    /// The plots around the element visited: whether each gives a scale (a band scale for bars).
    plots: Vec<bool>,
}

impl Check<'_> {
    /// What `it` is: an export of nsh/base/plot named `name`.
    fn is_plot(&self, it: &JSXOpeningElement<'_>, name: &str) -> bool {
        matches!(&it.name, JSXElementName::IdentifierReference(r)
            if self.imported.get(r.name.as_str()).is_some_and(|(from, export)| from == "nsh/base/plot" && export == name))
    }

    fn at(&self, offset: u32) -> String {
        let before = &self.source[..offset as usize];
        let line = before.matches('\n').count() + 1;
        let column = before.len() - before.rfind('\n').map_or(0, |i| i + 1) + 1;
        format!("{}:{line}:{column}", self.name)
    }
}

fn has_attribute(it: &JSXOpeningElement<'_>, names: &[&str]) -> bool {
    it.attributes.iter().any(|item| {
        matches!(item, JSXAttributeItem::Attribute(a)
            if matches!(&a.name, JSXAttributeName::Identifier(id) if names.contains(&id.name.as_str())))
    })
}

impl<'a> Visit<'a> for Check<'_> {
    fn visit_jsx_element(&mut self, it: &JSXElement<'a>) {
        let plot = self.is_plot(&it.opening_element, "Plot");
        if plot {
            self.plots.push(has_attribute(&it.opening_element, &["xScale", "yScale"]));
        }
        walk::walk_jsx_element(self, it);
        if plot {
            self.plots.pop();
        }
    }

    fn visit_jsx_opening_element(&mut self, it: &JSXOpeningElement<'a>) {
        if let JSXElementName::IdentifierReference(r) = &it.name
            && let Some(takes) = self.imported.get(r.name.as_str()).and_then(|k| self.known.get(k))
        {
            for item in &it.attributes {
                let JSXAttributeItem::Attribute(a) = item else { continue };
                let JSXAttributeName::Identifier(id) = &a.name else { continue };
                let prop = id.name.as_str();
                if takes.all.contains(prop) {
                    continue;
                }
                let at = self.at(id.span.start);
                self.problems.push(format!(
                    "{at}: <{}> has no prop `{prop}` (it would do nothing); it takes {}, and class and style",
                    r.name.as_str(),
                    takes.own.join(", ")
                ));
            }
        }
        if self.is_plot(it, "Bar") && self.plots.last() == Some(&false) {
            let at = self.at(it.span.start);
            self.problems.push(format!(
                "{at}: <Bar> stands in a band scale's bands, and its <Plot> has none: it would draw nothing; give the Plot \
                 xScale={{{{ type: \"band\" }}}} (upright bars) or yScale={{{{ type: \"band\" }}}} (bars across)"
            ));
        }
        walk::walk_jsx_opening_element(self, it);
    }
}

/// The card's props a component of `registry` does not take, one line each (run on a module that compiled).
pub fn unknown_props(name: &str, source: &str, registry: &Registry) -> Vec<String> {
    let allocator = Allocator::default();
    let Ok(source_type) = SourceType::from_path(name) else { return Vec::new() };
    let parsed = Parser::new(&allocator, source, source_type).parse();
    let known = components(registry);
    let mut imported = HashMap::new();
    for statement in &parsed.program.body {
        let Statement::ImportDeclaration(decl) = statement else { continue };
        let from = decl.source.value.as_str();
        for spec in decl.specifiers.iter().flatten() {
            if let ImportDeclarationSpecifier::ImportSpecifier(s) = spec {
                imported.insert(s.local.name.as_str().to_owned(), (from.to_owned(), s.imported.name().as_str().to_owned()));
            }
        }
    }
    let mut check = Check { name, source, known, imported, problems: Vec::new(), plots: Vec::new() };
    check.visit_program(&parsed.program);
    check.problems
}

#[cfg(test)]
mod tests {
    fn problems(source: &str) -> Vec<String> {
        super::unknown_props("Card.tsx", source, &nsh_base::registry())
    }

    #[test]
    fn a_prop_a_component_does_not_take_is_named_with_those_it_does() {
        let found = problems(
            "import { View } from \"nsh\";\nimport { Dot, Line, Plot } from \"nsh/base/plot\";\n\
             export default () => <Plot data={[]} x=\"i\" onHoverChange={() => {}} crossLineClass=\"w-px\">\n\
             <Line y=\"a\" class=\"stroke-primary\" />\n  <Dot y=\"a\" class=\"fill-primary\" /></Plot>;",
        );
        assert_eq!(found.len(), 1, "{found:?}");
        assert!(found[0].starts_with("Card.tsx:5:8: <Dot> has no prop `y`"), "{}", found[0]);
        assert!(found[0].contains("value"), "{}", found[0]);
    }

    #[test]
    fn host_props_events_renamed_imports_and_views_pass() {
        let found = problems(
            "import { View } from \"nsh\";\nimport { Slider as S } from \"nsh/base\";\nimport { Bar as B, Plot } from \"nsh/base/plot\";\n\
             export default () => <View anything={1}><S value={1} onChange={() => {}} testID=\"s\" style={{}} key=\"k\" />\n\
             <Plot data={[]} xScale={{ type: \"band\" }}><B value=\"v\" class=\"fill-primary\" /></Plot></View>;",
        );
        assert!(found.is_empty(), "{found:?}");
        let found = problems("import { Plot, Bar } from \"nsh/base/plot\";\nexport default () => <Plot data={[]} xScale={{ type: \"band\" }}><Bar y=\"v\" /></Plot>;");
        assert_eq!(found.len(), 1, "{found:?}");
    }

    #[test]
    fn bars_in_a_plot_without_a_band_scale_are_named() {
        let found = problems("import { Plot, Bar } from \"nsh/base/plot\";\nexport default () => <Plot data={[]} x=\"i\">\n  <Bar value=\"v\" /></Plot>;");
        assert_eq!(found.len(), 1, "{found:?}");
        assert!(found[0].starts_with("Card.tsx:3:3: <Bar> stands in a band scale's bands"), "{}", found[0]);
        assert!(found[0].contains("xScale={{ type: \"band\" }}"), "{}", found[0]);
    }
}
