# UI requirements: the viewer

What the viewer must look like and how it must behave. Most of these came from trying the viewer on the test
repository. See [design.md](../design.md) sections 8 and 10 (A3).

## The canvas

- **UI-1** *(done, user)* The map doesn't have to fit on screen all at once. It sits on a canvas you pan and zoom.
- **UI-2** *(done, user)* Panning by dragging must work reliably with the mouse, pen and touch, including on
  mobile. One drag must keep moving the map for as long as the finger or mouse moves. It must not stop after one
  small step.
- **UI-3** *(done, user)* Panning must never select text, and a drag must never count as a click.
- **UI-4** *(done)* A drag starts only after the pointer moves a few pixels, so clicks still work.
- **UI-5** *(done)* Zoom with Ctrl (or Cmd) plus scroll, a two-finger pinch, the zoom buttons, or the keys `+`, `-`
  and `0`. Plain scrolling pans. Zoom stays between 15% and 250%. A Fit button fits the map to the screen.
- **UI-6** *(done)* The view (position and zoom) and the set of open cards are remembered between visits.

## Layout

- **UI-7** *(done, user)* Components are arranged to keep arrows from turning into a mess. The layout is layered
  along the arrows, nested boxes are laid out with their contents, and arrows are routed at right angles (elkjs).
- **UI-8** *(done, user)* Cards are not split into separate sections by type. Cards of the same type sit close
  together when that doesn't make the layout messier.
- **UI-9** *(done)* Arrow direction can be switched between left to right and top to bottom.
- **UI-10** *(done)* The layout is deterministic for a given map and set of open cards.
- **UI-11** *(planned B)* Positions are keyed by element id, so cards stay put across time.

## Cards

- **UI-12** *(done, user)* The map shows more detail: below the map's own levels, each card opens into its code,
  down to individual classes, methods and functions, with the connections between them.
- **UI-13** *(done, user)* Code is not nested inside folder boxes. An element's source files (program code, API
  definitions, infrastructure definitions) sit straight inside it, each named by its path below the element's
  folder, and open into the declarations they hold. Methods sit inside their type. *(Option A, chosen by the
  user.)*
- **UI-14** *(done, user)* Every other file (build files, docs, assets, templates) goes in its own flat "Other
  files" section.
- **UI-15** *(done, user)* A card opens and closes with a + or − indicator on the left of its title. The indicator
  is large, at least as tall as both lines of the header. Clicking the header doesn't fold the card. *(This replaced
  an earlier request for the whole header to toggle with a single click.)*
- **UI-16** *(done, user)* Card headers stand out clearly from the background and from the card's body, both open
  and closed.
- **UI-17** *(done, user)* Clicking a card, including the body of an open card, selects it and shows its page.
- **UI-18** *(done, user)* Declarations with a special role carry an icon: where the program starts (main, and
  Python's `__main__` block), what runs when a package loads (init), constructors, and tests. Each icon has a name
  for screen readers and a tooltip, and the overview explains them.
- **UI-19** *(done, user)* A card's tooltip is its description.
- **UI-50** *(done)* Each file's code that runs when it loads has its own card, named "(top level)" (kind
  "top-level code"), next to its functions and classes.
- **UI-51** *(done)* The blocks of API definitions and infrastructure files have cards named by what they are:
  "gRPC service" (holding its "rpc" cards, inside the element that exposes it, naming the `.proto` file it comes
  from), "Terraform resource", "Terraform data source", "Terraform module" and
  "CI job".

## Arrows

- **UI-20** *(done, user)* It must be clear what an arrow points at. An arrow to something inside a closed card
  ends at that card and names its real target ("calls · gRPC → Cart store").
- **UI-21** *(done)* Arrows carry labels ("calls · gRPC", "writes · SQL"). An arrow that stands for code calls names
  them ("calls · gRPC: CartService.GetCart").
- **UI-22** *(done)* Arrows that share both ends merge into one, with a count.
- **UI-23** *(done)* Map relations are solid and coloured by kind (calls, data, other, deploys). Code links have
  their own styles: calls, gRPC, "may call" through an interface, and class hierarchy. A key in the overview
  explains every style.
- **UI-24** *(done, user)* With a container open, its relation arrows start and end at the code behind them, or at
  the files and declarations their evidence cites, not at the container's edge (CA-14, CA-15).
- **UI-25** *(done, user)* A relation is drawn once, between the cards on screen that hold the two ends of its
  code. Its code links are not drawn again. No container-level arrow repeats a code-level one (CA-12).
- **UI-26** *(done)* Import arrows join files. Call, gRPC and hierarchy arrows join declarations.
- **UI-52** *(done, user)* A gRPC call is drawn from the caller to the rpc card, then from the rpc card to the
  method handling it ("handled by"). An rpc's page lists who calls it and what handles it; a handler's page lists
  the rpcs it handles.
- **UI-53** *(done, user)* HTTP routes are cards in the interface that serves them, named by method and path and
  the file they are registered in; calls to them and their handlers are drawn like gRPC ones.
- **UI-54** *(done, user)* With deployments shown, a deployment's arrow goes from its object to the code reading
  the variables it sets ("sets PORT, REDIS_ADDR"); the object's page lists what it sets for which code, and a
  declaration's page what configures it.
- **UI-55** *(done, user)* An rpc card shows what it takes and returns ("GetCartRequest → Cart") and is labelled a
  streaming rpc when either side streams; its page lists both messages' fields. Messages get no cards.
- **UI-56** *(done, user)* A declaration that tests call says "tested by N" on its card and lists those tests on its
  page, even while test code is hidden; following one shows test code.
- **UI-57** *(done, user)* A route's or rpc's page says how many declarations a request reaches and which stores and
  services after them, with "Follow a request from here": it opens the cards on the way, lights the request's
  arrows and cards, dims the rest and fits them on screen; Escape or "Stop following" ends it.
- **UI-58** *(done, user)* With deployments shown, a skaffold artifact's arrows go to the Dockerfile it is built
  from and to the objects running its image; the pages of each list the others ("Built from", "Image run by",
  "Runs the image of", "Builds the image of").
- **UI-27** *(done)* Clicking an arrow lists what it stands for.

## Highlighting

- **UI-28** *(done, user)* Selecting a card highlights its arrows and neighbours.
- **UI-29** *(done, user)* Pointing at a card highlights its connections only while Ctrl is held. Without Ctrl,
  hovering changes nothing. Pressing or releasing Ctrl over a card updates the highlight at once.

## Toolbar and toggles

- **UI-30** *(done, user)* "Open all" opens every card except the "Other files" section and what is inside it.
  "Close all" closes every card, including groups.
- **UI-31** *(done, user)* Test code (test files and folders, and the calls to and from them) is hidden by default,
  and a "Tests" toggle shows it.
- **UI-32** *(done)* Generated code is hidden by default, with a toggle. Deploy arrows are off by default, with a
  toggle. Infrastructure cards can be hidden with a toggle.
- **UI-33** *(done)* Toggle states and the arrow direction are remembered between visits.

## The panel

- **UI-34** *(done)* With nothing selected, the panel shows an overview: the project, counts, the arrow key, the
  role icons, files with no owner, which files lack calls and why, how the map was made (brief, job, tool
  version), and the top-level elements.
- **UI-35** *(done)* An element's page shows its summary, details, the agent's description, relations both ways
  with their evidence linked to the cited lines on the web host and the code behind them, its children, facts,
  owned patterns and files.
- **UI-36** *(done)* A file's page lists its declarations, each linked to its line on the web host, with each
  one's description.
- **UI-37** *(done)* A declaration's page shows its role, its description, its calls in and out, its supertypes,
  and "Uses from outside the repository" (the libraries it uses). When the index found no calls, the page says
  so.
- **UI-38** *(done, user)* Descriptions appear on every page and in the lists of what is inside.
- **UI-39** *(done)* The panel can be closed and opened again, and that is remembered. The selection is kept in the
  URL hash, so a link opens the same card. Escape clears the selection.
- **UI-40** *(done)* Selecting something hidden (inside a closed card, or behind a toggle) opens and shows what is
  needed, then centres on it.

## Search

- **UI-41** *(done)* Search covers element names, ids, summaries and file paths. Arrow keys move through the
  results and Enter selects one.

## Visual design

- **UI-42** *(done, user)* The viewer must look designed, not like a raw dump: clear cards, distinct headers,
  readable labels, and colour by kind.
- **UI-43** *(done)* User-facing text is plain: short sentences that say what to do next. The hint line explains
  the gestures.
- **UI-44** *(done)* The viewer works with the keyboard (focus outlines, keyboard shortcuts) and labels its
  controls for screen readers.

## Later views (Phase A4 to C)

- **UI-45** *(planned A4)* A commit timeline that scales: a histogram with zoom. Picking a commit or range lights up
  the elements it changed.
- **UI-46** *(planned A5)* A change view for pull requests: the map at the base with touched elements highlighted,
  contract changes called out, an explanation panel that fills in when ready, and one-click file diffs.
- **UI-47** *(planned B)* Time travel: drag across epochs and the map changes. Boxes appear, retire, split and
  merge, with lineage arrows, and "ported" links between generations.
- **UI-48** *(planned D)* A shared timeline: eras as bands, epochs as markers, a collapsible lane per repository
  with a density histogram, semantic zoom (eras → epochs → weeks → commits), and jump to sha, PR or tag.
- **UI-49** *(planned C)* A deployment view (where things run), notes, and "ask about this" on element pages.
