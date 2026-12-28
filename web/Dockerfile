FROM node:22-alpine AS build
WORKDIR /app

COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund

COPY . .
RUN npm run build
# nginx names the build on every API answer, so that open tabs notice an update.
RUN BUILD=$(sed -n 's/.*name="kanbanos-build" content="\([0-9a-f]*\)".*/\1/p' dist/index.html) \
 && test -n "$BUILD" && sed -i "s/__WEB_BUILD__/$BUILD/" nginx.conf

FROM nginx:alpine
COPY --from=build /app/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html

EXPOSE 80
CMD ["nginx", "-g", "daemon off;"]
