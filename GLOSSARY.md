# Kommentaar

Kommentaar reads documentation comments in Go code and turns them into an OpenAPI specification.

## Language

**Endpoint**:
One HTTP operation, documented by a comment that starts with a method and a path, such as `POST /path`.
_Avoid_: route, handler, operation

**Directive**:
One line in an **Endpoint** comment that names a Go type or keyword for a part of the operation, such as `Query: queryRef` or `Response 200: resp`.
_Avoid_: annotation, ref line

**Location**:
Where an **Endpoint** uses a Go type: path, query, form or body. The request body and the response bodies share the body **Location**.
_Avoid_: context

**Reference**:
A Go type resolved for one **Location**. One Go type used in two **Locations** gives two **References**.
_Avoid_: ref, model

**Definition**:
A **Reference** emitted as a named schema that other schemas point to. The struct that a path, query or form **Directive** names is never a **Definition**: its fields become parameters. A slice or a wrapper of a type is not a **Definition** of its own: it points to the **Definition** of the type.
_Avoid_: component, model, schema

**Definition name**:
The package base name and type name of a **Definition**, such as `shared.Request`. When two **Definitions** share a base name, because they come from two packages or from two **Locations**, they are numbered in the order the **Endpoints** first use them: `shared.Request`, `shared.Request2`.
_Avoid_: ref key, lookup
