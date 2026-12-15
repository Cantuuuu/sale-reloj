# Reloj

Reloj mide cuánto tiempo usa cada mesa y propone el cobro a SALE. Está pensado para billar, renta por hora, ludotecas y otros negocios con mesas. El dueño configura la tarifa, ve qué sigue corriendo y consulta el resumen del día. Reloj no cobra ni mueve dinero: SALE manda el pago a tu cuenta y Reloj guarda un reporte.

## Empieza

Necesitas Docker, Go 1.27, Node 24 y pnpm.

1. Clona el repositorio e instala las pruebas:

   ```sh
   cd e2e
   pnpm install
   pnpm exec playwright install chromium
   cd ..
   ```

2. Corre `make dev` y abre http://localhost:8780. En el tablero puedes probar el pago como cliente, entrar como comercio y ver los eventos que recibe el módulo.

## Pantallas

| Quién    | Para qué                                                                                    |
| -------- | ------------------------------------------------------------------------------------------- |
| Cliente  | Elige una mesa corriendo y propone su cobro a SALE.                                         |
| Equipo   | Ve las mesas corriendo y propone un cobro.                                                  |
| Comercio | Inicia y cancela relojes, configura la tarifa, anota efectivo y consulta el resumen diario. |

![Pantalla de cliente](docs/capturas/customer-390.png)

![Pantalla de equipo](docs/capturas/team-390.png)

![Pantalla del comercio con el resumen diario](docs/capturas/merchant-1280.png)

Para volver a generar las imágenes, corre `make dev` y, en otra terminal, `make capturas`.

## Cómo se calcula

Configura, por ejemplo, **$60 por hora** y una fracción de **15 minutos**. Cada fracción cuesta $15; si pasan 16 minutos, se cobran dos fracciones: **$30**. Reloj calcula el importe en el servidor y copia la tarifa al iniciar cada mesa, así que un cambio de tarifa no altera los relojes que ya están corriendo.

## Qué guarda y qué no

Reloj guarda tus mesas, tarifas, sesiones, los totales propuestos y los pagos que SALE confirma. También guarda los cierres en efectivo que anota el dueño y marca los pagos que llegan después del cierre. No guarda datos personales de quien paga y no recibe ni mueve el dinero.

## Decisiones y límites

- No hay clave de enlace: SALE indica el comercio en las pantallas públicas y verifica el pase del dueño en las operaciones privadas.
- Proponer un cobro de SALE no detiene el reloj: ese cierre ocurre solo cuando llega `payment.paid`. Si la propuesta vence, el reloj sigue corriendo.
- Si llega un pago después de cerrar la mesa, Reloj lo marca como pago de más. Revisa el aviso y, si corresponde, devuélvelo desde tu cuenta de SALE.
- “Pagó en efectivo” es una anotación del dueño. **SALE no comprueba el efectivo.**
- El resumen solo cuenta los cobros que se hicieron con Reloj; no ve los pagos que anotaste directamente en SALE.
- La pantalla de equipo solo propone cobros. SALE todavía no ofrece un pase de equipo verificable para iniciar o detener relojes.
- [Peticiones para SALE](docs/peticiones-sale.md).

## Comandos

| Comando         | Para qué                                                       |
| --------------- | -------------------------------------------------------------- |
| `make dev`      | Levanta SALE y Reloj.                                          |
| `make check`    | Revisa formato, errores de Go y tipos del navegador.           |
| `make test`     | Corre las pruebas del servidor.                                |
| `make conforme` | Revisa el contrato con SALE; necesita `make dev` corriendo.    |
| `make e2e`      | Prueba pagos completos en un navegador.                        |
| `make capturas` | Genera las imágenes del README; necesita `make dev` corriendo. |
| `make audit`    | Revisa vulnerabilidades conocidas en dependencias.             |
| `make stop`     | Apaga SALE y borra los datos de prueba.                        |

## Para publicarlo

La publicación, el registro y los secretos los manejas tú:

1. Confirma que pasen `make check`, `make test`, `make e2e` y `make audit`.
2. Prepara tu servidor con HTTPS y PostgreSQL 18 o más nuevo. Antes de cada versión corre `/server migrate`.
3. Revisa la ficha y el `icon.png` cuadrado (de 128 a 512 px y hasta 256 KB), y completa `website`, `keywords` y `business_types`.
4. Pide una llave de registro a [sale@crucerlabs.com](mailto:sale@crucerlabs.com); sirve para un módulo y vence a los 30 días.
5. Publica el módulo con las direcciones de `kit/produccion.env`, `MODULE_DATABASE_URL` y `SALE_MODULE_SECRET`. No uses el secreto de `dev/env.sh`: es público.
6. En tu terminal, corre `make registro DIRECCION=<la de tu módulo>` y pega tu llave. SALE te muestra el secreto una sola vez; guárdalo en `SALE_MODULE_SECRET` en tu servidor, nunca en Git.

SALE revisará la ficha, los datos que guarda y los servicios que usa. Si cambias la ficha después, pide que aprueben la nueva antes de quitar o mover rutas.

## Licencia

El código es MIT. SALE compilado (`ghcr.io/sale-mx/sale-dev`) es solo para desarrollar y probar módulos.
