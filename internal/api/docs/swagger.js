if (typeof SwaggerUIBundle === "function") {
  SwaggerUIBundle({
    dom_id: "#swagger-ui",
    url: "/openapi.json",
    validatorUrl: null,
    supportedSubmitMethods: [],
    persistAuthorization: false,
    plugins: [
      () => ({
        wrapComponents: {
          authorizeBtn: () => () => null,
          authorizationBtn: () => () => null
        }
      })
    ]
  });
} else {
  document.getElementById("swagger-ui").textContent =
    "Swagger UI could not load. The OpenAPI JSON link remains available.";
}
