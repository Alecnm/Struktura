(class_declaration
 name: (identifier) @name.definition.class
 ) @definition.class

(class_declaration
 name: (identifier) @method.receiver
 body: (declaration_list
   (method_declaration
     name: (identifier) @name.definition.method) @definition.method))

(class_declaration
 (base_list (_) @name.reference.class)
 ) @reference.class

(interface_declaration
 name: (identifier) @name.definition.interface
 ) @definition.interface

(interface_declaration
 name: (identifier) @type.definition.owner
 body: (declaration_list
   (method_declaration
     name: (identifier) @name.definition.method) @definition.method))

(interface_declaration
 (base_list (_) @name.reference.interface)
 ) @reference.interface

(object_creation_expression
 type: (identifier) @name.reference.class
 ) @reference.class

(variable_declaration
 type: (identifier) @name.reference.class
 ) @reference.class

(using_directive
  name: (identifier) @import.alias
  (qualified_name) @import.module) @import.spec

(using_directive
  (qualified_name) @import.module
  !name) @import.spec

(using_directive
  (identifier) @import.module
  !name) @import.spec

(invocation_expression
 function:
  (member_access_expression
    expression: (identifier) @reference.qualifier
    name: (identifier) @name.reference.call
 )
) @reference.call

(invocation_expression
 function: (identifier) @name.reference.call
) @reference.call

(namespace_declaration
 name: (identifier) @name.definition.module
) @definition.module

(parameter
 type: (identifier) @type.binding.type
 name: (identifier) @type.binding.name) @type.binding

(variable_declaration
 type: (identifier) @type.binding.type
 (variable_declarator
   name: (identifier) @type.binding.name)) @type.binding
